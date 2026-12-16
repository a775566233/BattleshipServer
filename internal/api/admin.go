package api

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"BattleshipServer/internal/db"
	"BattleshipServer/internal/mailer"
	"BattleshipServer/internal/models"
)

func (s *Server) handleAdminDashboard(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	emailCfg := s.Store.GetEmailConfig(s.Cfg.Email)
	writeJSON(w, http.StatusOK, map[string]any{
		"stats":       s.Store.GetDashboardStats(s.Rooms.Count()),
		"pvpLimits":   s.Store.GetPVPLimits(),
		"emailConfig": emailCfg.ToPublic(),
	})
}

func (s *Server) handleAdminSettings(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		emailCfg := s.Store.GetEmailConfig(s.Cfg.Email)
		writeJSON(w, http.StatusOK, map[string]any{
			"defaultMaxSlots": s.Store.GetDefaultMaxSlots(),
			"pvpLimits":       s.Store.GetPVPLimits(),
			"emailConfig":     emailCfg.ToPublic(),
		})

	case http.MethodPut:
		var req struct {
			DefaultMaxSlots *int                `json:"defaultMaxSlots"`
			PVPLimits       *models.PVPLimits   `json:"pvpLimits"`
			EmailConfig     *models.EmailConfig `json:"emailConfig"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "配置格式错误")
			return
		}
		if req.DefaultMaxSlots != nil {
			v := *req.DefaultMaxSlots
			if v < 0 {
				v = 0
			}
			if err := s.Store.SetSetting("default_max_slots", strconv.Itoa(v)); err != nil {
				writeError(w, http.StatusInternalServerError, "更新默认栏位上限失败")
				return
			}
		}
		if req.PVPLimits != nil {
			if req.PVPLimits.MaxShipsPerFleet < 1 {
				req.PVPLimits.MaxShipsPerFleet = 1
			}
			if err := s.Store.SetPVPLimits(*req.PVPLimits); err != nil {
				writeError(w, http.StatusInternalServerError, "更新 PVP 限制失败")
				return
			}
		}
		if req.EmailConfig != nil {
			cur := s.Store.GetEmailConfig(s.Cfg.Email)
			next := *req.EmailConfig
			// Keep existing SMTP password if admin left the password box blank
			if strings.TrimSpace(next.SMTPPass) == "" {
				next.SMTPPass = cur.SMTPPass
			}
			next = next.Normalize()
			if err := s.Store.SetEmailConfig(next); err != nil {
				writeError(w, http.StatusInternalServerError, "更新邮箱 SMTP 配置失败")
				return
			}
		}
		emailCfg := s.Store.GetEmailConfig(s.Cfg.Email)
		writeJSON(w, http.StatusOK, map[string]any{
			"defaultMaxSlots": s.Store.GetDefaultMaxSlots(),
			"pvpLimits":       s.Store.GetPVPLimits(),
			"emailConfig":     emailCfg.ToPublic(),
		})

	default:
		writeError(w, http.StatusMethodNotAllowed, "不支持的方法")
	}
}

func (s *Server) handleAdminTestEmail(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req struct {
		ToEmail string `json:"toEmail"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	toEmail, err := normalizeAndValidateEmail(req.ToEmail)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	emailCfg := s.Store.GetEmailConfig(s.Cfg.Email)
	if err := mailer.SendTestEmail(emailCfg, toEmail); err != nil {
		writeError(w, http.StatusBadGateway, "测试邮件发送失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "测试邮件已成功发送至 " + toEmail,
	})
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	q := r.URL.Query().Get("q")
	users, err := s.Store.ListUsers(q)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "获取玩家列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users":           users,
		"defaultMaxSlots": s.Store.GetDefaultMaxSlots(),
	})
}

func (s *Server) handleAdminUserItem(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/admin/users/")
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) == 0 {
		writeError(w, http.StatusBadRequest, "缺少用户 ID")
		return
	}
	uid, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || uid <= 0 {
		writeError(w, http.StatusBadRequest, "无效的用户 ID")
		return
	}

	// GET /api/admin/users/:id/saves
	if len(parts) == 2 && parts[1] == "saves" {
		if r.Method != http.MethodGet {
			writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
			return
		}
		slots, err := s.Store.ListSaveSlots(uid)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "获取玩家存档失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"slots": slots})
		return
	}

	// PUT /api/admin/users/:id
	if len(parts) == 1 && r.Method == http.MethodPut {
		var req struct {
			MaxSlots        *int    `json:"maxSlots"`
			UseDefaultSlots bool    `json:"useDefaultSlots"`
			Banned          *bool   `json:"banned"`
			Role            *string `json:"role"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		if err := s.Store.UpdateUserAdmin(uid, req.MaxSlots, req.UseDefaultSlots, req.Banned, req.Role); err != nil {
			writeError(w, http.StatusInternalServerError, "更新玩家配置失败")
			return
		}
		updated, err := s.Store.GetUserByID(uid)
		if err != nil {
			writeError(w, http.StatusNotFound, "用户不存在")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"user": updated})
		return
	}

	writeError(w, http.StatusNotFound, "未知管理员接口")
}

func (s *Server) handleAdminDeleteSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 DELETE")
		return
	}
	idStr := strings.TrimPrefix(r.URL.Path, "/api/admin/saves/")
	slotID, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || slotID <= 0 {
		writeError(w, http.StatusBadRequest, "无效存档 ID")
		return
	}
	if err := s.Store.DeleteSaveSlot(slotID, 0, true); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "存档不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "删除存档失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminRooms(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	// Admin sees ALL rooms including hidden rooms!
	writeJSON(w, http.StatusOK, map[string]any{
		"rooms": s.Rooms.ListRooms(true),
	})
}

func (s *Server) handleAdminCloseRoom(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 DELETE")
		return
	}
	roomID := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/admin/rooms/"))
	if ok := s.Rooms.CloseRoom(roomID, "房间已被管理员强制关闭"); !ok {
		writeError(w, http.StatusNotFound, "房间不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleAdminExports(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	list, err := s.Store.ListExports(200)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "获取导出码列表失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"exports": list})
}

func (s *Server) handleAdminDeleteExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 DELETE")
		return
	}
	code := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/admin/exports/"))
	if err := s.Store.DeleteExport(code); err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "导出码不存在")
			return
		}
		writeError(w, http.StatusInternalServerError, "删除导出码失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
