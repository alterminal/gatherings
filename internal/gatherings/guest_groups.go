package gatherings

// JSON API for the guest group pages (群組管理) migrated to the React front
// end: group list with member counts and ordering arrows, create/edit/
// delete, move up/down and the member checklist.

import (
	"errors"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"

	"gatherings/internal/database"
	"gatherings/internal/model"
)

const groupNameUniqueIndex = "uq_gathering_guest_groups_gathering_id_name"

// guestGroupOrder is the display order every page shares for a gathering's
// groups: the host's chosen order, then oldest first among rows sharing a
// position — every row written before Position existed carries 0, so such
// rows keep the creation order they were listed in before.
const guestGroupOrder = "position ASC, created_at ASC, id ASC"

func (h *Handler) registerGuestGroupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/gatherings/{id}/groups", h.apiListGuestGroups)
	mux.HandleFunc("POST /api/gatherings/{id}/groups", h.apiCreateGuestGroup)
	mux.HandleFunc("GET /api/gatherings/{id}/groups/{groupID}", h.apiGetGuestGroup)
	mux.HandleFunc("PUT /api/gatherings/{id}/groups/{groupID}", h.apiUpdateGuestGroup)
	mux.HandleFunc("DELETE /api/gatherings/{id}/groups/{groupID}", h.apiDeleteGuestGroup)
	mux.HandleFunc("POST /api/gatherings/{id}/groups/{groupID}/move", h.apiMoveGuestGroup)
	mux.HandleFunc("GET /api/gatherings/{id}/groups/{groupID}/members", h.apiGuestGroupMembers)
	mux.HandleFunc("PUT /api/gatherings/{id}/groups/{groupID}/members", h.apiSaveGuestGroupMembers)
}

// apiGuestGroup is one group row of the list: its member count and whether
// the ↑ ↓ arrows can move it in either direction.
type apiGuestGroup struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	MemberCount int64  `json:"memberCount"`
	CanMoveUp   bool   `json:"canMoveUp"`
	CanMoveDown bool   `json:"canMoveDown"`
}

type apiGuestGroupsResponse struct {
	Gathering apiPageGathering `json:"gathering"`
	Groups    []apiGuestGroup  `json:"groups"`
}

type apiGuestGroupName struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type apiGroupMemberChoice struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Account  string `json:"account"`
	Selected bool   `json:"selected"`
}

type apiGroupMembersResponse struct {
	Gathering   apiPageGathering       `json:"gathering"`
	Group       apiGuestGroupName      `json:"group"`
	Guests      []apiGroupMemberChoice `json:"guests"`
	MemberCount int                    `json:"memberCount"`
}

// groupMemberCounts counts every group's members in one query, limited to
// both the group and the guest belonging to the gathering.
func (h *Handler) groupMemberCounts(r *http.Request, g *model.Gathering) (map[uuid.UUID]int64, error) {
	var counts []struct {
		GroupID uuid.UUID
		Count   int64
	}
	err := h.db.WithContext(r.Context()).Model(&model.GuestGroupMember{}).
		Select("gathering_guest_group_members.group_id, COUNT(*) AS count").
		Joins("JOIN gathering_guest_groups grp ON grp.id = gathering_guest_group_members.group_id").
		Joins("JOIN gathering_guests guest ON guest.id = gathering_guest_group_members.guest_id").
		Where("grp.gathering_id = ? AND guest.gathering_id = ?", g.ID, g.ID).
		Group("gathering_guest_group_members.group_id").Scan(&counts).Error
	if err != nil {
		return nil, err
	}
	byGroup := make(map[uuid.UUID]int64, len(counts))
	for _, count := range counts {
		byGroup[count.GroupID] = count.Count
	}
	return byGroup, nil
}

func (h *Handler) loadGuestGroups(r *http.Request, g *model.Gathering) (apiGuestGroupsResponse, error) {
	resp := apiGuestGroupsResponse{
		Gathering: pageGathering(g),
		Groups:    []apiGuestGroup{},
	}
	var groups []model.GuestGroup
	if err := h.db.WithContext(r.Context()).Where("gathering_id = ?", g.ID).
		Order(guestGroupOrder).Find(&groups).Error; err != nil {
		return resp, err
	}
	byGroup, err := h.groupMemberCounts(r, g)
	if err != nil {
		return resp, err
	}
	for i, group := range groups {
		resp.Groups = append(resp.Groups, apiGuestGroup{
			ID:          group.ID.String(),
			Name:        group.Name,
			MemberCount: byGroup[group.ID],
			CanMoveUp:   i > 0,
			CanMoveDown: i < len(groups)-1,
		})
	}
	return resp, nil
}

func (h *Handler) apiListGuestGroups(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	resp, err := h.loadGuestGroups(r, g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) apiGetGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	group, ok := h.apiOwnedGuestGroup(w, r, g)
	if !ok {
		return
	}
	byGroup, err := h.groupMemberCounts(r, g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, apiGuestGroup{
		ID:          group.ID.String(),
		Name:        group.Name,
		MemberCount: byGroup[group.ID],
	})
}

func (h *Handler) apiCreateGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	name, msg := parseGuestGroupName(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	group := model.GuestGroup{GatheringID: g.ID, Name: name}
	// A new group joins the end of the host's order: MAX(position)+1, which
	// also puts it after legacy rows that all carry 0.
	var maxPos int
	if err := h.db.WithContext(r.Context()).Model(&model.GuestGroup{}).
		Where("gathering_id = ?", g.ID).
		Select("COALESCE(MAX(position), 0)").
		Scan(&maxPos).Error; err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	group.Position = maxPos + 1
	if err := h.db.WithContext(r.Context()).Create(&group).Error; err != nil {
		h.writeGuestGroupError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, apiGuestGroup{ID: group.ID.String(), Name: group.Name})
}

func (h *Handler) apiUpdateGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	group, ok := h.apiOwnedGuestGroup(w, r, g)
	if !ok {
		return
	}
	name, msg := parseGuestGroupName(r)
	if msg != "" {
		writeAPIError(w, http.StatusUnprocessableEntity, msg)
		return
	}
	result := h.db.WithContext(r.Context()).Model(group).Where("gathering_id = ?", g.ID).Update("name", name)
	if result.Error != nil {
		h.writeGuestGroupError(w, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		writeAPIError(w, http.StatusNotFound, "找不到群組。")
		return
	}
	writeJSON(w, http.StatusOK, apiGuestGroup{ID: group.ID.String(), Name: name})
}

func (h *Handler) apiDeleteGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	group, ok := h.apiOwnedGuestGroup(w, r, g)
	if !ok {
		return
	}
	// 外鍵只清除這個群組的成員關聯，賓客及其他群組不受影響。
	// 獎品的限定群組欄位沒有外鍵，於同一交易內改回所有人可抽；先刪群組
	// 再清獎品，與獎品寫入時的共享鎖配合，不會留下指向已刪群組的獎品。
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		if err := tx.Delete(group).Error; err != nil {
			return err
		}
		return tx.Model(&model.Prize{}).
			Where("gathering_id = ? AND group_id = ?", g.ID, group.ID).
			Update("group_id", nil).Error
	})
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// apiMoveGuestGroup moves one group one step up or down the host's order and
// renumbers the whole list. A move past either end changes nothing.
func (h *Handler) apiMoveGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	group, ok := h.apiOwnedGuestGroup(w, r, g)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到群組。")
		return
	}
	offset := 0
	switch r.PostForm.Get("direction") {
	case "up":
		offset = -1
	case "down":
		offset = 1
	default:
		writeAPIError(w, http.StatusNotFound, "找不到群組。")
		return
	}
	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// Lock the whole list before renumbering: two hosts moving groups at
		// once would otherwise read the same order and write conflicting
		// positions. SQLite has no FOR UPDATE; its transaction takes the
		// write lock up front instead.
		var groups []model.GuestGroup
		if err := tx.Clauses(clause.Locking{Strength: "UPDATE"}).
			Where("gathering_id = ?", g.ID).
			Order(guestGroupOrder).Find(&groups).Error; err != nil {
			return err
		}
		index := -1
		for i := range groups {
			if groups[i].ID == group.ID {
				index = i
				break
			}
		}
		if index < 0 {
			return gorm.ErrRecordNotFound
		}
		neighbour := index + offset
		if neighbour < 0 || neighbour >= len(groups) {
			return nil
		}
		groups[index], groups[neighbour] = groups[neighbour], groups[index]
		// The full renumber is what makes legacy rows (all position 0)
		// movable and leaves no ties behind, whichever pair was swapped.
		for i := range groups {
			if groups[i].Position == i+1 {
				continue
			}
			if err := tx.Model(&model.GuestGroup{}).
				Where("id = ?", groups[i].ID).
				Update("position", i+1).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeAPIError(w, http.StatusNotFound, "找不到群組。")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	resp, err := h.loadGuestGroups(r, g)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) apiGuestGroupMembers(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	group, ok := h.apiOwnedGuestGroup(w, r, g)
	if !ok {
		return
	}
	resp, err := h.loadGuestGroupMembers(r, g, group)
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) loadGuestGroupMembers(r *http.Request, g *model.Gathering, group *model.GuestGroup) (apiGroupMembersResponse, error) {
	resp := apiGroupMembersResponse{
		Gathering: pageGathering(g),
		Group:     apiGuestGroupName{ID: group.ID.String(), Name: group.Name},
		Guests:    []apiGroupMemberChoice{},
	}
	var guests []model.Guest
	if err := h.db.WithContext(r.Context()).Where("gathering_id = ?", g.ID).
		Order("created_at ASC, id ASC").Find(&guests).Error; err != nil {
		return resp, err
	}
	var members []model.GuestGroupMember
	if err := h.db.WithContext(r.Context()).Where("group_id = ?", group.ID).Find(&members).Error; err != nil {
		return resp, err
	}
	selected := make(map[uuid.UUID]bool, len(members))
	for _, member := range members {
		selected[member.GuestID] = true
	}
	for _, guest := range guests {
		resp.Guests = append(resp.Guests, apiGroupMemberChoice{
			ID:       guest.ID.String(),
			Name:     guest.Name,
			Account:  guest.Account,
			Selected: selected[guest.ID],
		})
		if selected[guest.ID] {
			resp.MemberCount++
		}
	}
	return resp, nil
}

func (h *Handler) apiSaveGuestGroupMembers(w http.ResponseWriter, r *http.Request) {
	acc := h.apiAccount(w, r)
	if acc == nil {
		return
	}
	g := h.apiOwnedGathering(w, r, acc)
	if g == nil {
		return
	}
	group, ok := h.apiOwnedGuestGroup(w, r, g)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		writeAPIError(w, http.StatusUnprocessableEntity, "無法讀取成員名單，請重新提交。")
		return
	}
	ids := make([]uuid.UUID, 0, len(r.PostForm["guest_ids"]))
	seen := make(map[uuid.UUID]bool)
	for _, raw := range r.PostForm["guest_ids"] {
		id, err := uuid.Parse(strings.TrimSpace(raw))
		if err != nil || id == uuid.Nil {
			writeAPIError(w, http.StatusNotFound, "找不到賓客。")
			return
		}
		if !seen[id] {
			ids = append(ids, id)
			seen[id] = true
		}
	}

	err := h.db.WithContext(r.Context()).Transaction(func(tx *gorm.DB) error {
		// 第一個交易操作先取得寫入鎖：SQLite 不支援 FOR UPDATE，先讀後寫
		// 可能無法升級鎖；無值變更的 UPDATE 也可序列化 PostgreSQL 的同群組保存。
		// UpdateColumn 不改 UpdatedAt，且同時確認群組仍存在於這場活動。
		lock := tx.Model(&model.GuestGroup{}).Where("id = ? AND gathering_id = ?", group.ID, g.ID).
			UpdateColumn("name", gorm.Expr("name"))
		if lock.Error != nil {
			return lock.Error
		}
		if lock.RowsAffected == 0 {
			return gorm.ErrRecordNotFound
		}
		if len(ids) > 0 {
			var guests []model.Guest
			if err := tx.Select("id").Clauses(clause.Locking{Strength: "SHARE"}).
				Where("gathering_id = ? AND id IN ?", g.ID, ids).Find(&guests).Error; err != nil {
				return err
			}
			if len(guests) != len(ids) {
				return gorm.ErrRecordNotFound
			}
		}
		// 僅移除未勾選成員，保留既有關聯的加入時間；空選取表示清空本群組。
		remove := tx.Where("group_id = ?", group.ID)
		if len(ids) > 0 {
			remove = remove.Where("guest_id NOT IN ?", ids)
		}
		if err := remove.Delete(&model.GuestGroupMember{}).Error; err != nil {
			return err
		}
		if len(ids) == 0 {
			return nil
		}
		members := make([]model.GuestGroupMember, len(ids))
		for i, id := range ids {
			members[i] = model.GuestGroupMember{GroupID: group.ID, GuestID: id}
		}
		return tx.Clauses(clause.OnConflict{DoNothing: true}).CreateInBatches(&members, 100).Error
	})
	if errors.Is(err, gorm.ErrRecordNotFound) {
		writeAPIError(w, http.StatusNotFound, "找不到賓客。")
		return
	}
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"memberCount": len(ids)})
}

// apiOwnedGuestGroup loads the group addressed by the route, provided it
// belongs to the gathering, answering 404 JSON otherwise.
func (h *Handler) apiOwnedGuestGroup(w http.ResponseWriter, r *http.Request, g *model.Gathering) (*model.GuestGroup, bool) {
	id, err := uuid.Parse(r.PathValue("groupID"))
	if err != nil {
		writeAPIError(w, http.StatusNotFound, "找不到群組。")
		return nil, false
	}
	var group model.GuestGroup
	err = h.db.WithContext(r.Context()).First(&group, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &group, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		writeAPIError(w, http.StatusNotFound, "找不到群組。")
	default:
		writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
	}
	return nil, false
}

func parseGuestGroupName(r *http.Request) (string, string) {
	if err := r.ParseForm(); err != nil {
		return "", "無法讀取表單，請重新提交。"
	}
	name := strings.TrimSpace(r.PostForm.Get("name"))
	if name == "" {
		return name, "請輸入群組名稱。"
	}
	if utf8.RuneCountInString(name) > maxNameRunes {
		return name, "群組名稱不得超過 255 字。"
	}
	return name, ""
}

func (h *Handler) writeGuestGroupError(w http.ResponseWriter, err error) {
	if database.UniqueConstraint(err) == groupNameUniqueIndex {
		writeAPIError(w, http.StatusUnprocessableEntity, "這場活動已有同名群組，請使用其他名稱。")
		return
	}
	writeAPIError(w, http.StatusInternalServerError, "系統發生錯誤，請稍後再試。")
}
