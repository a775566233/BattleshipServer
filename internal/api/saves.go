package api

import (
	"crypto/rand"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"strconv"
	"strings"

	"BattleshipServer/internal/db"
)

type savePayload struct {
	Name        string `json:"name"`
	Mode        string `json:"mode"`
	Description string `json:"description"`
	PayloadJSON string `json:"payloadJson"`
}

func (s *Server) handleSavesRoot(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	switch r.Method {
	case http.MethodGet:
		slots, err := s.Store.ListSaveSlots(u.ID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "读取服务器存档失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"slots":    slots,
			"used":     len(slots),
			"maxSlots": u.EffectiveSlots,
		})

	case http.MethodPost:
		var req savePayload
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "存档数据格式错误")
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = "未命名配置存档"
		}
		if req.Mode == "" {
			req.Mode = "sandbox"
		}
		if strings.TrimSpace(req.PayloadJSON) == "" {
			writeError(w, http.StatusBadRequest, "存档内容不能为空")
			return
		}
		slot, err := s.Store.CreateSaveSlot(u.ID, name, req.Mode, strings.TrimSpace(req.Description), req.PayloadJSON)
		if err != nil {
			if errors.Is(err, db.ErrSlotLimitHit) {
				writeError(w, http.StatusForbidden, fmt.Sprintf("服务器存储栏位已满（上限 %d 个），请覆盖或删除旧存档，或联系管理员扩容", u.EffectiveSlots))
				return
			}
			writeError(w, http.StatusInternalServerError, "保存失败: "+err.Error())
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"slot": slot})

	default:
		writeError(w, http.StatusMethodNotAllowed, "不支持的方法")
	}
}

func (s *Server) handleSaveItem(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	idStr := strings.TrimPrefix(r.URL.Path, "/api/saves/")
	slotID, err := strconv.ParseInt(strings.TrimSpace(idStr), 10, 64)
	if err != nil || slotID <= 0 {
		writeError(w, http.StatusBadRequest, "无效的存档 ID")
		return
	}

	switch r.Method {
	case http.MethodPut:
		var req savePayload
		if err := decodeJSON(r, &req); err != nil {
			writeError(w, http.StatusBadRequest, "请求格式错误")
			return
		}
		name := strings.TrimSpace(req.Name)
		if name == "" {
			name = "未命名配置存档"
		}
		if req.Mode == "" {
			req.Mode = "sandbox"
		}
		slot, err := s.Store.UpdateSaveSlot(slotID, u.ID, name, req.Mode, strings.TrimSpace(req.Description), req.PayloadJSON)
		if err != nil {
			if errors.Is(err, db.ErrNotFound) {
				writeError(w, http.StatusNotFound, "存档不存在或无权限修改")
				return
			}
			writeError(w, http.StatusInternalServerError, "更新存档失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"slot": slot})

	case http.MethodDelete:
		if err := s.Store.DeleteSaveSlot(slotID, u.ID, u.Role == "admin"); err != nil {
			if errors.Is(err, db.ErrNotFound) {
				writeError(w, http.StatusNotFound, "存档不存在")
				return
			}
			writeError(w, http.StatusInternalServerError, "删除存档失败")
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})

	default:
		writeError(w, http.StatusMethodNotAllowed, "不支持的方法")
	}
}

type exportPayload struct {
	Title       string `json:"title"`
	Mode        string `json:"mode"`
	Description string `json:"description"`
	PayloadJSON string `json:"payloadJson"`
}

func generateExportCode() string {
	const chars = "ABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	var b strings.Builder
	b.WriteString("BS-")
	for i := 0; i < 6; i++ {
		n, _ := rand.Int(rand.Reader, big.NewInt(int64(len(chars))))
		b.WriteByte(chars[n.Int64()])
	}
	return b.String()
}

func (s *Server) handleCreateExport(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	u := currentUser(r)
	var req exportPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	title := strings.TrimSpace(req.Title)
	if title == "" {
		title = u.Username + " 分享的战役配置"
	}
	if req.Mode == "" {
		req.Mode = "sandbox"
	}
	if strings.TrimSpace(req.PayloadJSON) == "" {
		writeError(w, http.StatusBadRequest, "导出内容不能为空")
		return
	}

	var code string
	for attempt := 0; attempt < 8; attempt++ {
		code = generateExportCode()
		if _, err := s.Store.GetExportByCode(code, false); errors.Is(err, db.ErrNotFound) {
			break
		}
	}

	uid := u.ID
	rec, err := s.Store.CreateExport(code, &uid, u.Username, title, req.Mode, strings.TrimSpace(req.Description), req.PayloadJSON)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成导出码失败: "+err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{"export": rec})
}

func (s *Server) handleGetExportByCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	code := strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/api/exports/"))
	if code == "" {
		writeError(w, http.StatusBadRequest, "请输入导出码")
		return
	}
	rec, err := s.Store.GetExportByCode(code, true)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "未找到该导出码对应的配置")
			return
		}
		writeError(w, http.StatusInternalServerError, "查询导出码失败")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"export": rec})
}
