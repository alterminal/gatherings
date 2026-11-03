package gatherings

// This file serves the host-facing check-in QR code page of one gathering:
// the single door QR every guest scans. It encodes the gathering's
// /checkin/{key} link, which opens the check-in page where each guest
// signs in with their own account and password. Opening the page is also
// where the gathering's check-in key gets issued — a gathering still
// missing its key receives one, and an existing key is reused so a poster
// already printed never goes stale behind the host's back.

import (
	"context"
	"encoding/base64"
	"errors"
	"html/template"
	"net/http"
	"strings"

	qrcode "github.com/skip2/go-qrcode"
	"gorm.io/gorm"

	"gatherings/internal/model"
	"gatherings/internal/web"
)

const (
	// checkinKeyLength is how many characters a generated check-in key
	// counts. Keys are unique across all gatherings and a key alone opens
	// its gathering's check-in page, so they draw longer than the
	// per-event account and password codes: 31^8 ≈ 852 billion
	// combinations.
	checkinKeyLength = 8

	// The unique indexes a check-in key insert can violate: the key value
	// is global, the gathering index guards one key per gathering.
	checkinKeyUniqueIndex          = "uq_gathering_checkin_keys_key"
	checkinKeyGatheringUniqueIndex = "uq_gathering_checkin_keys_gathering_id"

	// qrImageSize is the pixel size of the generated QR PNG. 1024 stays a
	// few kilobytes and stays crisp printed large for a door poster.
	qrImageSize = 1024
)

// registerQRCodeRoutes mounts the check-in QR code page route on mux. It
// nests under /gatherings/{id} like the other host pages and reuses the
// {id} segment name the gathering routes already registered.
func (h *Handler) registerQRCodeRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/qrcodes", h.doorQR)
}

// doorQR renders the gathering's door QR page: the shared check-in link
// as one large QR, with the URL as text for unscannable situations. The
// QR embeds the PNG as a data URI so the page prints from a single
// request with no image round trips.
func (h *Handler) doorQR(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}

	key, err := h.gatheringKey(r.Context(), g)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}

	// The QR must survive being scanned off paper at a distance, so it
	// carries an absolute URL built from the request — see the page's
	// hint about opening it under a phone-reachable host before printing.
	base := externalBaseURL(r)
	url := base + "/checkin/" + key
	png, err := qrcode.Encode(url, qrcode.Medium, qrImageSize)
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	h.render.Render(w, http.StatusOK, "qrcodes", web.QRCodesView{
		// The page doubles as a print sheet, so it carries no navigation —
		// the card's link back to the dashboard is the only way out.
		Nav:       web.Nav{Hidden: true},
		Gathering: *g,
		URL:       url,
		QR:        template.URL("data:image/png;base64," + base64.StdEncoding.EncodeToString(png)),
		BaseURL:   base,
	})
}

// gatheringKey loads the gathering's check-in key, issuing one when the
// gathering has none yet.
func (h *Handler) gatheringKey(ctx context.Context, g *model.Gathering) (string, error) {
	var existing model.CheckinKey
	err := h.db.WithContext(ctx).First(&existing, "gathering_id = ?", g.ID).Error
	switch {
	case err == nil:
		return existing.Key, nil
	case errors.Is(err, gorm.ErrRecordNotFound):
		return h.issueCheckinKey(ctx, g)
	default:
		return "", err
	}
}

// issueCheckinKey mints and stores the gathering's check-in key. A redraw
// past a collision with another gathering's key reuses the same
// generated-code machinery as guest accounts; losing the race on the
// one-key-per-gathering index (two tabs issuing at once) adopts the
// stored key instead of failing.
func (h *Handler) issueCheckinKey(ctx context.Context, g *model.Gathering) (string, error) {
	for attempt := 0; attempt < guestCreateAttempts; attempt++ {
		key, err := randomCode(checkinKeyLength)
		if err != nil {
			return "", err
		}
		err = h.db.WithContext(ctx).Create(&model.CheckinKey{GatheringID: g.ID, Key: key}).Error
		switch {
		case err == nil:
			return key, nil
		case uniqueConstraint(err) == checkinKeyUniqueIndex:
			continue // collision with another event's key: redraw
		case uniqueConstraint(err) == checkinKeyGatheringUniqueIndex:
			var existing model.CheckinKey
			if loadErr := h.db.WithContext(ctx).First(&existing, "gathering_id = ?", g.ID).Error; loadErr == nil {
				return existing.Key, nil
			}
			return "", err
		default:
			return "", err
		}
	}
	return "", gorm.ErrDuplicatedKey
}

// externalBaseURL reconstructs the absolute origin the visitor used,
// scheme included, so printed QR codes point at a URL phones can actually
// reach. X-Forwarded-Proto is honored for deployments behind a TLS proxy.
func externalBaseURL(r *http.Request) string {
	scheme := "http"
	if proto := strings.TrimSpace(strings.Split(r.Header.Get("X-Forwarded-Proto"), ",")[0]); proto != "" {
		scheme = proto
	} else if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host
}
