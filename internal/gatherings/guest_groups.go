package gatherings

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
	"gatherings/internal/web"
)

const groupNameUniqueIndex = "uq_gathering_guest_groups_gathering_id_name"

// guestGroupOrder is the display order every page shares for a gathering's
// groups: the host's chosen order, then oldest first among rows sharing a
// position — every row written before Position existed carries 0, so such
// rows keep the creation order they were listed in before.
const guestGroupOrder = "position ASC, created_at ASC, id ASC"

func (h *Handler) registerGuestGroupRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /gatherings/{id}/groups", h.listGuestGroups)
	mux.HandleFunc("GET /gatherings/{id}/groups/new", h.newGuestGroupForm)
	mux.HandleFunc("POST /gatherings/{id}/groups", h.createGuestGroup)
	mux.HandleFunc("GET /gatherings/{id}/groups/{groupID}/edit", h.editGuestGroupForm)
	mux.HandleFunc("POST /gatherings/{id}/groups/{groupID}", h.updateGuestGroup)
	mux.HandleFunc("POST /gatherings/{id}/groups/{groupID}/delete", h.deleteGuestGroup)
	mux.HandleFunc("POST /gatherings/{id}/groups/{groupID}/move", h.moveGuestGroup)
	mux.HandleFunc("GET /gatherings/{id}/groups/{groupID}/members", h.guestGroupMembers)
	mux.HandleFunc("POST /gatherings/{id}/groups/{groupID}/members", h.saveGuestGroupMembers)
}

func (h *Handler) listGuestGroups(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	var groups []model.GuestGroup
	if err := h.db.WithContext(r.Context()).Where("gathering_id = ?", g.ID).
		Order(guestGroupOrder).Find(&groups).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}

	// 一次統計整場活動，不為每個群組另查成員；兩端均限定於同場活動。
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
		h.serverError(w, r, acc)
		return
	}
	byGroup := make(map[uuid.UUID]int64, len(counts))
	for _, count := range counts {
		byGroup[count.GroupID] = count.Count
	}
	view := web.GuestGroupsView{Nav: h.navGathering(acc, g, "groups"), Gathering: *g}
	for i, group := range groups {
		view.Groups = append(view.Groups, web.GuestGroupSummary{
			Group:       group,
			MemberCount: byGroup[group.ID],
			CanMoveUp:   i > 0,
			CanMoveDown: i < len(groups)-1,
		})
	}
	h.render.Render(w, http.StatusOK, "groups", view)
}

func (h *Handler) newGuestGroupForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	h.renderGuestGroupForm(w, http.StatusOK, acc, g, nil, "", "")
}

func (h *Handler) createGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	name, msg := parseGuestGroupName(r)
	if msg != "" {
		h.renderGuestGroupForm(w, http.StatusUnprocessableEntity, acc, g, nil, name, msg)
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
		h.serverError(w, r, acc)
		return
	}
	group.Position = maxPos + 1
	if err := h.db.WithContext(r.Context()).Create(&group).Error; err != nil {
		h.guestGroupWriteError(w, r, acc, g, nil, name, err)
		return
	}
	http.Redirect(w, r, guestGroupsPath(g.ID), http.StatusSeeOther)
}

func (h *Handler) editGuestGroupForm(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	group, ok := h.ownedGuestGroup(w, r, acc, g)
	if !ok {
		return
	}
	h.renderGuestGroupForm(w, http.StatusOK, acc, g, group, group.Name, "")
}

func (h *Handler) updateGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	group, ok := h.ownedGuestGroup(w, r, acc, g)
	if !ok {
		return
	}
	name, msg := parseGuestGroupName(r)
	if msg != "" {
		h.renderGuestGroupForm(w, http.StatusUnprocessableEntity, acc, g, group, name, msg)
		return
	}
	result := h.db.WithContext(r.Context()).Model(group).Where("gathering_id = ?", g.ID).Update("name", name)
	if result.Error != nil {
		h.guestGroupWriteError(w, r, acc, g, group, name, result.Error)
		return
	}
	if result.RowsAffected == 0 {
		http.NotFound(w, r)
		return
	}
	http.Redirect(w, r, guestGroupsPath(g.ID), http.StatusSeeOther)
}

func (h *Handler) deleteGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	group, ok := h.ownedGuestGroup(w, r, acc, g)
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
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, guestGroupsPath(g.ID), http.StatusSeeOther)
}

// moveGuestGroup moves one group one step up or down the host's order and
// renumbers the whole list. The move form posts direction=up|down from the
// group list's arrow buttons; a move past either end changes nothing.
func (h *Handler) moveGuestGroup(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	group, ok := h.ownedGuestGroup(w, r, acc, g)
	if !ok {
		return
	}
	if err := r.ParseForm(); err != nil {
		http.NotFound(w, r)
		return
	}
	offset := 0
	switch r.PostForm.Get("direction") {
	case "up":
		offset = -1
	case "down":
		offset = 1
	default:
		http.NotFound(w, r)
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
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, guestGroupsPath(g.ID), http.StatusSeeOther)
}

func (h *Handler) guestGroupMembers(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	group, ok := h.ownedGuestGroup(w, r, acc, g)
	if !ok {
		return
	}
	h.renderGuestGroupMembers(w, r, http.StatusOK, acc, g, group, "")
}

func (h *Handler) saveGuestGroupMembers(w http.ResponseWriter, r *http.Request) {
	acc := h.requireAccount(w, r)
	if acc == nil {
		return
	}
	g, ok := h.ownedGathering(w, r, acc)
	if !ok {
		return
	}
	group, ok := h.ownedGuestGroup(w, r, acc, g)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 1<<20)
	if err := r.ParseForm(); err != nil {
		h.renderGuestGroupMembers(w, r, http.StatusUnprocessableEntity, acc, g, group, "無法讀取成員名單，請重新提交。")
		return
	}
	ids := make([]uuid.UUID, 0, len(r.PostForm["guest_ids"]))
	seen := make(map[uuid.UUID]bool)
	for _, raw := range r.PostForm["guest_ids"] {
		id, err := uuid.Parse(raw)
		if err != nil || id == uuid.Nil {
			http.NotFound(w, r)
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
		http.NotFound(w, r)
		return
	}
	if err != nil {
		h.serverError(w, r, acc)
		return
	}
	http.Redirect(w, r, guestGroupPath(g.ID, group.ID)+"/members?saved=1", http.StatusSeeOther)
}

func (h *Handler) ownedGuestGroup(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering) (*model.GuestGroup, bool) {
	id, err := uuid.Parse(r.PathValue("groupID"))
	if err != nil {
		http.NotFound(w, r)
		return nil, false
	}
	var group model.GuestGroup
	err = h.db.WithContext(r.Context()).First(&group, "id = ? AND gathering_id = ?", id, g.ID).Error
	switch {
	case err == nil:
		return &group, true
	case errors.Is(err, gorm.ErrRecordNotFound):
		http.NotFound(w, r)
		return nil, false
	default:
		h.serverError(w, r, acc)
		return nil, false
	}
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

func guestGroupsPath(gatheringID uuid.UUID) string {
	return "/gatherings/" + gatheringID.String() + "/groups"
}

func guestGroupPath(gatheringID, groupID uuid.UUID) string {
	return guestGroupsPath(gatheringID) + "/" + groupID.String()
}

func (h *Handler) renderGuestGroupForm(w http.ResponseWriter, status int, acc *model.Account, g *model.Gathering, group *model.GuestGroup, name, msg string) {
	view := web.GuestGroupFormView{
		Nav: h.navGathering(acc, g, "groups"), GatheringID: g.ID,
		Name: name, Error: msg, Action: guestGroupsPath(g.ID),
		Title: "新增群組", SubmitLabel: "新增群組",
	}
	if group != nil {
		view.Action = guestGroupPath(g.ID, group.ID)
		view.Title, view.SubmitLabel = "編輯群組", "儲存變更"
		view.DeleteAction = view.Action + "/delete"
		view.MembersAction = view.Action + "/members"
	}
	h.render.Render(w, status, "group_form", view)
}

func (h *Handler) guestGroupWriteError(w http.ResponseWriter, r *http.Request, acc *model.Account, g *model.Gathering, group *model.GuestGroup, name string, err error) {
	if database.UniqueConstraint(err) == groupNameUniqueIndex {
		h.renderGuestGroupForm(w, http.StatusUnprocessableEntity, acc, g, group, name, "這場活動已有同名群組，請使用其他名稱。")
		return
	}
	h.serverError(w, r, acc)
}

func (h *Handler) renderGuestGroupMembers(w http.ResponseWriter, r *http.Request, status int, acc *model.Account, g *model.Gathering, group *model.GuestGroup, msg string) {
	var guests []model.Guest
	if err := h.db.WithContext(r.Context()).Where("gathering_id = ?", g.ID).
		Order("created_at ASC, id ASC").Find(&guests).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	var members []model.GuestGroupMember
	if err := h.db.WithContext(r.Context()).Where("group_id = ?", group.ID).Find(&members).Error; err != nil {
		h.serverError(w, r, acc)
		return
	}
	selected := make(map[uuid.UUID]bool, len(members))
	for _, member := range members {
		selected[member.GuestID] = true
	}
	view := web.GuestGroupMembersView{
		Nav: h.navGathering(acc, g, "groups"), Gathering: *g, Group: *group,
		Action: guestGroupPath(g.ID, group.ID) + "/members", Error: msg,
		Saved: status == http.StatusOK && r.URL.Query().Get("saved") == "1",
	}
	for _, guest := range guests {
		view.Guests = append(view.Guests, web.GuestGroupChoice{Guest: guest, Selected: selected[guest.ID]})
		if selected[guest.ID] {
			view.MemberCount++
		}
	}
	h.render.Render(w, status, "group_members", view)
}
