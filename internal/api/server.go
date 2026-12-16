package api

import (
	"context"
	"embed"
	"encoding/json"
	"net/http"
	"strings"
	"sync"

	"BattleshipServer/internal/auth"
	"BattleshipServer/internal/config"
	"BattleshipServer/internal/db"
	"BattleshipServer/internal/logger"
	"BattleshipServer/internal/models"
	"BattleshipServer/internal/room"
)

type ctxKey string

const userCtxKey ctxKey = "auth_user"

type Server struct {
	Cfg       *config.Config
	CfgPath   string
	cfgMu     sync.Mutex
	Store     *db.Store
	Rooms     *room.Manager
	AdminHTML []byte
}

func NewServer(cfg *config.Config, cfgPath string, store *db.Store, rooms *room.Manager, adminFS embed.FS) *Server {
	htmlBytes, _ := adminFS.ReadFile("internal/admin/admin.html")
	return &Server{
		Cfg:       cfg,
		CfgPath:   cfgPath,
		Store:     store,
		Rooms:     rooms,
		AdminHTML: htmlBytes,
	}
}

func (s *Server) syncConfigToDisk() error {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	if err := config.Save(s.CfgPath, s.Cfg); err != nil {
		logger.Error("system", "同步配置写入 "+s.CfgPath+" 失败", err.Error())
		return err
	}
	return nil
}

func (s *Server) Routes() http.Handler {
	mux := http.NewServeMux()

	// Health & Public info
	mux.HandleFunc("/api/health", s.handleHealth)
	mux.HandleFunc("/api/pvp/limits", s.handleGetPVPLimits)

	// Auth (Email Verification Registration + Login + Email Password Reset)
	mux.HandleFunc("/api/auth/register/send-code", s.handleSendRegisterCode)
	mux.HandleFunc("/api/auth/register", s.handleRegister)
	mux.HandleFunc("/api/auth/login", s.handleLogin)
	mux.HandleFunc("/api/auth/password/send-code", s.handleSendPasswordResetCode)
	mux.HandleFunc("/api/auth/password/reset", s.handleResetPassword)
	mux.HandleFunc("/api/auth/me", s.requireAuth(s.handleMe))

	// Cloud Save Slots (Registered Users Only; guests use localStorage!)
	mux.HandleFunc("/api/saves", s.requireAuth(s.handleSavesRoot))
	mux.HandleFunc("/api/saves/", s.requireAuth(s.handleSaveItem))

	// Export Codes (GET is public for guests & users; POST requires login to upload to server)
	mux.HandleFunc("/api/exports", s.requireAuth(s.handleCreateExport))
	mux.HandleFunc("/api/exports/", s.handleGetExportByCode)

	// PVP Rooms & WebSocket
	mux.HandleFunc("/api/rooms", s.handleRoomsRoot)
	mux.HandleFunc("/api/rooms/by-code/", s.handleRoomByCode)
	mux.HandleFunc("/api/rooms/", s.requireAuth(s.handleRoomAction))
	mux.HandleFunc("/ws/rooms/", s.handleRoomWS)

	// Admin APIs (Admin Role Required)
	mux.HandleFunc("/api/admin/dashboard", s.requireAdmin(s.handleAdminDashboard))
	mux.HandleFunc("/api/admin/settings", s.requireAdmin(s.handleAdminSettings))
	mux.HandleFunc("/api/admin/email/test", s.requireAdmin(s.handleAdminTestEmail))
	mux.HandleFunc("/api/admin/logs", s.requireAdmin(s.handleAdminLogs))
	mux.HandleFunc("/api/admin/users", s.requireAdmin(s.handleAdminUsers))
	mux.HandleFunc("/api/admin/users/", s.requireAdmin(s.handleAdminUserItem))
	mux.HandleFunc("/api/admin/saves/", s.requireAdmin(s.handleAdminDeleteSave))
	mux.HandleFunc("/api/admin/rooms", s.requireAdmin(s.handleAdminRooms))
	mux.HandleFunc("/api/admin/rooms/", s.requireAdmin(s.handleAdminCloseRoom))
	mux.HandleFunc("/api/admin/exports", s.requireAdmin(s.handleAdminExports))
	mux.HandleFunc("/api/admin/exports/", s.requireAdmin(s.handleAdminDeleteExport))

	// Embedded Admin Web Console
	mux.HandleFunc("/admin", s.handleAdminPage)
	mux.HandleFunc("/admin/", s.handleAdminPage)
	mux.HandleFunc("/", s.handleRootInfo)

	return s.corsMiddleware(mux)
}

func (s *Server) corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if origin == "" {
			origin = "*"
		}
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Authorization")
		w.Header().Set("Access-Control-Allow-Credentials", "true")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	emailCfg := s.Store.GetEmailConfig(s.Cfg.Email)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"dbDriver":     s.Store.Driver,
		"rooms":        s.Rooms.Count(),
		"emailEnabled": emailCfg.Enabled && strings.TrimSpace(emailCfg.SMTPHost) != "",
	})
}

func (s *Server) handleRootInfo(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"service":  "BattleshipServer",
		"dbDriver": s.Store.Driver,
		"adminWeb": "/admin",
		"health":   "/api/health",
	})
}

func (s *Server) handleAdminPage(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(s.AdminHTML)
}

func (s *Server) extractUser(r *http.Request) (*models.User, error) {
	raw := r.Header.Get("Authorization")
	token := ""
	if strings.HasPrefix(strings.ToLower(raw), "bearer ") {
		token = strings.TrimSpace(raw[7:])
	} else if q := r.URL.Query().Get("token"); q != "" {
		token = strings.TrimSpace(q)
	}
	if token == "" {
		return nil, http.ErrNoCookie
	}
	claims, err := auth.VerifyToken(s.Cfg.JWTSecret, token)
	if err != nil {
		return nil, err
	}
	u, err := s.Store.GetUserByID(claims.UserID)
	if err != nil {
		return nil, err
	}
	if u.Banned {
		return nil, errUserBanned
	}
	return u, nil
}

var errUserBanned = &apiErr{code: http.StatusForbidden, msg: "账号已被管理员封禁"}

type apiErr struct {
	code int
	msg  string
}

func (e *apiErr) Error() string { return e.msg }

func (s *Server) requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		u, err := s.extractUser(r)
		if err != nil {
			if ae, ok := err.(*apiErr); ok {
				writeError(w, ae.code, ae.msg)
				return
			}
			writeError(w, http.StatusUnauthorized, "请先登录账号（游客无法访问服务器存储或联机功能）")
			return
		}
		ctx := context.WithValue(r.Context(), userCtxKey, u)
		next(w, r.WithContext(ctx))
	}
}

func (s *Server) requireAdmin(next http.HandlerFunc) http.HandlerFunc {
	return s.requireAuth(func(w http.ResponseWriter, r *http.Request) {
		u := currentUser(r)
		if u == nil || u.Role != "admin" {
			writeError(w, http.StatusForbidden, "需要管理员权限")
			return
		}
		next(w, r)
	})
}

func currentUser(r *http.Request) *models.User {
	u, _ := r.Context().Value(userCtxKey).(*models.User)
	return u
}

func writeJSON(w http.ResponseWriter, status int, data any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(data)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]any{"error": msg})
}

func decodeJSON(r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, 4<<20) // up to 4MB sandbox/config payload
	dec := json.NewDecoder(r.Body)
	return dec.Decode(dst)
}
