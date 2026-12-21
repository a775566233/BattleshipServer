package api

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"BattleshipServer/internal/db"
	"BattleshipServer/internal/logger"
	"BattleshipServer/internal/mailer"
	"BattleshipServer/internal/models"

	"golang.org/x/crypto/bcrypt"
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
			s.Cfg.DefaultMaxSlots = v
			_ = s.syncConfigToDisk()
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
		configSynced := false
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
			s.Cfg.Email = next
			if err := s.syncConfigToDisk(); err != nil {
				writeError(w, http.StatusInternalServerError, "数据库已保存，但同步写入 config.json 失败: "+err.Error())
				return
			}
			configSynced = true
			mode := "STARTTLS/明文"
			if next.UseSSL {
				mode = "隐式 SSL/TLS"
			}
			logger.Info("smtp",
				"管理员已更新 SMTP 配置并同步至 "+s.CfgPath,
				"启用状态="+strconv.FormatBool(next.Enabled)+" | 主机="+next.SMTPHost+":"+strconv.Itoa(next.SMTPPort)+" ("+mode+") | 账号="+next.SMTPUser+" | 发件人="+next.FromEmail,
			)
		}
		emailCfg := s.Store.GetEmailConfig(s.Cfg.Email)
		writeJSON(w, http.StatusOK, map[string]any{
			"defaultMaxSlots": s.Store.GetDefaultMaxSlots(),
			"pvpLimits":       s.Store.GetPVPLimits(),
			"emailConfig":     emailCfg.ToPublic(),
			"configSynced":    configSynced,
			"configPath":      s.CfgPath,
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
		ToEmail     string              `json:"toEmail"`
		EmailConfig *models.EmailConfig `json:"emailConfig"`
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

	savedCfg := s.Store.GetEmailConfig(s.Cfg.Email)
	testCfg := savedCfg
	if req.EmailConfig != nil {
		testCfg = *req.EmailConfig
		if strings.TrimSpace(testCfg.SMTPPass) == "" {
			testCfg.SMTPPass = savedCfg.SMTPPass
		}
		testCfg = testCfg.Normalize()
	}

	res, sendErr := mailer.SendTestEmail(testCfg, toEmail)
	if sendErr != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{
			"ok":    false,
			"error": "测试邮件发送失败: " + sendErr.Error(),
			"hint":  res.Hint,
			"trace": res.Trace,
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "测试邮件已成功发送至 " + toEmail,
		"trace":   res.Trace,
	})
}

func (s *Server) handleAdminLogs(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		cat := r.URL.Query().Get("category")
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 {
			limit = 100
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"logs":    logger.List(cat, limit),
			"logFile": "./data/server.log",
		})
	case http.MethodDelete:
		cat := r.URL.Query().Get("category")
		logger.Clear(cat)
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET / DELETE")
	}
}

func (s *Server) handleAdminUsers(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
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

	case http.MethodPost:
		var req struct {
			Username      string `json:"username"`
			Password      string `json:"password"`
			Email         string `json:"email"`
			EmailVerified *bool  `json:"emailVerified"`
			Role          string `json:"role"`
			MaxSlots      *int   `json:"maxSlots"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		username := strings.TrimSpace(req.Username)
		password := strings.TrimSpace(req.Password)
		if len(username) < 2 || len(username) > 32 {
			writeError(w, http.StatusBadRequest, "用户名长度需为 2～32 个字符")
			return
		}
		if strings.Contains(username, "@") {
			writeError(w, http.StatusBadRequest, "用户名不能包含 @ 符号")
			return
		}
		if len(password) < 4 || len(password) > 64 {
			writeError(w, http.StatusBadRequest, "密码长度需为 4～64 个字符")
			return
		}

		email := ""
		emailVerified := false
		if strings.TrimSpace(req.Email) != "" {
			normEmail, err := normalizeAndValidateEmail(req.Email)
			if err != nil {
				writeError(w, http.StatusBadRequest, err.Error())
				return
			}
			email = normEmail
			if req.EmailVerified == nil || *req.EmailVerified {
				emailVerified = true
			}
		}

		role := strings.ToLower(strings.TrimSpace(req.Role))
		if role == "" {
			role = "user"
		}
		if role != "user" && role != "admin" {
			writeError(w, http.StatusBadRequest, "角色只能为 user 或 admin")
			return
		}

		if _, err := s.Store.GetUserByUsername(username); err == nil {
			writeError(w, http.StatusConflict, "用户名已存在，请换一个")
			return
		}
		if email != "" {
			if _, err := s.Store.GetUserByEmail(email); err == nil {
				writeError(w, http.StatusConflict, "该邮箱已被其他账号使用")
				return
			}
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "密码加密失败")
			return
		}

		u, err := s.Store.CreateUserWithEmail(username, email, string(hash), role, emailVerified)
		if err != nil {
			if errors.Is(err, db.ErrDuplicateEmail) {
				writeError(w, http.StatusConflict, "该邮箱已被其他账号使用")
				return
			}
			if errors.Is(err, db.ErrDuplicate) {
				writeError(w, http.StatusConflict, "用户名已存在，请换一个")
				return
			}
			writeError(w, http.StatusInternalServerError, "创建用户失败: "+err.Error())
			return
		}

		if req.MaxSlots != nil && *req.MaxSlots >= 0 {
			if err := s.Store.UpdateUserAdmin(u.ID, req.MaxSlots, false, nil, nil); err == nil {
				if refreshed, gErr := s.Store.GetUserByID(u.ID); gErr == nil {
					u = refreshed
				}
			}
		}

		adminUser := currentUser(r)
		adminName := "admin"
		if adminUser != nil {
			adminName = adminUser.Username
		}
		emailDisp := email
		if emailDisp == "" {
			emailDisp = "未绑定"
		}
		logger.Info("auth",
			fmt.Sprintf("管理员 %s 创建了用户: %s (角色=%s, 邮箱=%s, 栏位上限=%d)", adminName, u.Username, u.Role, emailDisp, u.EffectiveSlots),
			"",
		)
		writeJSON(w, http.StatusCreated, map[string]any{"user": u})

	default:
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET / POST")
	}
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

	// PUT /api/admin/users/:id (Full Update: username, email, emailVerified, password, role, maxSlots, banned)
	if len(parts) == 1 && r.Method == http.MethodPut {
		target, err := s.Store.GetUserByID(uid)
		if err != nil {
			writeError(w, http.StatusNotFound, "用户不存在")
			return
		}
		var req struct {
			Username        *string `json:"username"`
			Email           *string `json:"email"`
			ClearEmail      bool    `json:"clearEmail"`
			EmailVerified   *bool   `json:"emailVerified"`
			Password        *string `json:"password"`
			MaxSlots        *int    `json:"maxSlots"`
			UseDefaultSlots bool    `json:"useDefaultSlots"`
			Banned          *bool   `json:"banned"`
			Role            *string `json:"role"`
		}
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		adminUser := currentUser(r)

		var cleanUsername *string
		if req.Username != nil {
			un := strings.TrimSpace(*req.Username)
			if len(un) < 2 || len(un) > 32 {
				writeError(w, http.StatusBadRequest, "用户名长度需为 2～32 个字符")
				return
			}
			if strings.Contains(un, "@") {
				writeError(w, http.StatusBadRequest, "用户名不能包含 @ 符号")
				return
			}
			if un != target.Username {
				if existing, err := s.Store.GetUserByUsername(un); err == nil && existing.ID != uid {
					writeError(w, http.StatusConflict, "用户名已存在，请换一个")
					return
				}
				cleanUsername = &un
			}
		}

		var cleanEmail *string
		clearEmail := req.ClearEmail
		if req.Email != nil {
			rawEmail := strings.TrimSpace(*req.Email)
			if rawEmail == "" {
				clearEmail = true
			} else {
				normEmail, err := normalizeAndValidateEmail(rawEmail)
				if err != nil {
					writeError(w, http.StatusBadRequest, err.Error())
					return
				}
				if normEmail != target.Email {
					if existing, err := s.Store.GetUserByEmail(normEmail); err == nil && existing.ID != uid {
						writeError(w, http.StatusConflict, "该邮箱已被其他账号使用")
						return
					}
					cleanEmail = &normEmail
				}
			}
		}

		var newPassHash *string
		if req.Password != nil && strings.TrimSpace(*req.Password) != "" {
			pw := strings.TrimSpace(*req.Password)
			if len(pw) < 4 || len(pw) > 64 {
				writeError(w, http.StatusBadRequest, "密码长度需为 4～64 个字符")
				return
			}
			h, err := bcrypt.GenerateFromPassword([]byte(pw), bcrypt.DefaultCost)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "密码加密失败")
				return
			}
			hs := string(h)
			newPassHash = &hs
		}

		var cleanRole *string
		if req.Role != nil {
			rl := strings.ToLower(strings.TrimSpace(*req.Role))
			if rl != "user" && rl != "admin" {
				writeError(w, http.StatusBadRequest, "角色只能为 user 或 admin")
				return
			}
			if target.Role == "admin" && rl != "admin" {
				if adminUser != nil && adminUser.ID == uid {
					writeError(w, http.StatusBadRequest, "不能取消当前登录管理员自身的管理员权限")
					return
				}
				if s.Store.CountAdmins() <= 1 {
					writeError(w, http.StatusBadRequest, "系统至少需要保留一名管理员")
					return
				}
			}
			cleanRole = &rl
		}

		if req.Banned != nil && *req.Banned {
			if adminUser != nil && adminUser.ID == uid {
				writeError(w, http.StatusBadRequest, "不能封禁当前登录的管理员账号")
				return
			}
			if target.Role == "admin" && s.Store.CountAdmins() <= 1 {
				writeError(w, http.StatusBadRequest, "不能封禁唯一管理员账号")
				return
			}
		}

		if err := s.Store.UpdateUserProfileAdmin(uid, cleanUsername, cleanEmail, clearEmail, req.EmailVerified, newPassHash); err != nil {
			if errors.Is(err, db.ErrDuplicate) {
				writeError(w, http.StatusConflict, "用户名已存在，请换一个")
				return
			}
			if errors.Is(err, db.ErrDuplicateEmail) {
				writeError(w, http.StatusConflict, "该邮箱已被其他账号使用")
				return
			}
			writeError(w, http.StatusInternalServerError, "更新用户资料失败")
			return
		}
		if err := s.Store.UpdateUserAdmin(uid, req.MaxSlots, req.UseDefaultSlots, req.Banned, cleanRole); err != nil {
			writeError(w, http.StatusInternalServerError, "更新玩家配置失败")
			return
		}
		updated, err := s.Store.GetUserByID(uid)
		if err != nil {
			writeError(w, http.StatusNotFound, "用户不存在")
			return
		}
		adminName := "admin"
		if adminUser != nil {
			adminName = adminUser.Username
		}
		logger.Info("auth", fmt.Sprintf("管理员 %s 更新了用户 #%d (%s)", adminName, updated.ID, updated.Username), "")
		writeJSON(w, http.StatusOK, map[string]any{"user": updated})
		return
	}

	// DELETE /api/admin/users/:id
	if len(parts) == 1 && r.Method == http.MethodDelete {
		target, err := s.Store.GetUserByID(uid)
		if err != nil {
			writeError(w, http.StatusNotFound, "用户不存在")
			return
		}
		adminUser := currentUser(r)
		if adminUser != nil && adminUser.ID == uid {
			writeError(w, http.StatusBadRequest, "不能删除当前登录的管理员账号")
			return
		}
		if target.Role == "admin" && s.Store.CountAdmins() <= 1 {
			writeError(w, http.StatusBadRequest, "系统至少需要保留一名管理员，无法删除")
			return
		}
		if err := s.Store.DeleteUser(uid); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				writeError(w, http.StatusNotFound, "用户不存在")
				return
			}
			writeError(w, http.StatusInternalServerError, "删除用户失败")
			return
		}
		adminName := "admin"
		if adminUser != nil {
			adminName = adminUser.Username
		}
		logger.Info("auth", fmt.Sprintf("管理员 %s 删除了用户 #%d (%s)", adminName, target.ID, target.Username), "")
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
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
