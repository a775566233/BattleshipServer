package api

import (
	"errors"
	"net/http"
	"strings"
	"time"

	"BattleshipServer/internal/auth"
	"BattleshipServer/internal/db"

	"golang.org/x/crypto/bcrypt"
)

type authPayload struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req authPayload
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
	if len(password) < 4 || len(password) > 64 {
		writeError(w, http.StatusBadRequest, "密码长度需为 4～64 个字符")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码加密失败")
		return
	}

	u, err := s.Store.CreateUser(username, string(hash), "user")
	if err != nil {
		if errors.Is(err, db.ErrDuplicate) {
			writeError(w, http.StatusConflict, "用户名已存在，请换一个")
			return
		}
		writeError(w, http.StatusInternalServerError, "注册失败: "+err.Error())
		return
	}

	token, err := auth.SignToken(s.Cfg.JWTSecret, u.ID, u.Username, u.Role, 7*24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发令牌失败")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"token": token,
		"user":  u,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req authPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	username := strings.TrimSpace(req.Username)
	u, err := s.Store.GetUserByUsername(username)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}
	if u.Banned {
		writeError(w, http.StatusForbidden, "该账号已被管理员封禁")
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Password)); err != nil {
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}

	token, err := auth.SignToken(s.Cfg.JWTSecret, u.ID, u.Username, u.Role, 7*24*time.Hour)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "签发令牌失败")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user":  u,
	})
}

func (s *Server) handleMe(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 GET")
		return
	}
	u := currentUser(r)
	writeJSON(w, http.StatusOK, map[string]any{
		"user":      u,
		"pvpLimits": s.Store.GetPVPLimits(),
	})
}
