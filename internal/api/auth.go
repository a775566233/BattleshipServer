package api

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"BattleshipServer/internal/auth"
	"BattleshipServer/internal/db"
	"BattleshipServer/internal/logger"
	"BattleshipServer/internal/mailer"

	"golang.org/x/crypto/bcrypt"
)

const (
	purposeRegister      = "register"
	purposeResetPassword = "reset_password"
	maxVerifyAttempts    = 5
)

type loginPayload struct {
	Username string `json:"username"` // accepts username OR email
	Password string `json:"password"`
}

type sendCodePayload struct {
	Email string `json:"email"`
}

type registerPayload struct {
	Username string `json:"username"`
	Email    string `json:"email"`
	Code     string `json:"code"`
	Password string `json:"password"`
}

type resetPasswordPayload struct {
	Email       string `json:"email"`
	Code        string `json:"code"`
	NewPassword string `json:"newPassword"`
}

func normalizeAndValidateEmail(raw string) (string, error) {
	trimmed := strings.ToLower(strings.TrimSpace(raw))
	if trimmed == "" || len(trimmed) > 190 {
		return "", errors.New("请输入有效的邮箱地址")
	}
	parsed, err := mail.ParseAddress(trimmed)
	if err != nil || !strings.EqualFold(parsed.Address, trimmed) {
		return "", errors.New("邮箱格式不正确，请输入如 name@example.com")
	}
	parts := strings.Split(trimmed, "@")
	if len(parts) != 2 || parts[0] == "" || !strings.Contains(parts[1], ".") || strings.HasPrefix(parts[1], ".") || strings.HasSuffix(parts[1], ".") {
		return "", errors.New("邮箱格式不正确，请检查域名部分")
	}
	return trimmed, nil
}

func generateSixDigitCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1000000))
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%06d", n.Int64()), nil
}

func (s *Server) hashVerificationCode(email, purpose, code string) string {
	sum := sha256.Sum256([]byte(s.Cfg.JWTSecret + "|" + purpose + "|" + email + "|" + strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}

func (s *Server) issueEmailCode(w http.ResponseWriter, email, purpose string) {
	emailCfg := s.Store.GetEmailConfig(s.Cfg.Email)

	// Enforce resend cooldown per (email, purpose)
	if latest, err := s.Store.GetLatestEmailVerification(email, purpose); err == nil {
		elapsed := time.Since(latest.CreatedAt)
		cooldown := time.Duration(emailCfg.ResendSec) * time.Second
		if elapsed < cooldown {
			remain := int((cooldown - elapsed).Seconds()) + 1
			writeError(w, http.StatusTooManyRequests, fmt.Sprintf("验证码发送过于频繁，请 %d 秒后再试", remain))
			return
		}
	}

	code, err := generateSixDigitCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "生成验证码失败")
		return
	}

	expiresAt := time.Now().UTC().Add(time.Duration(emailCfg.CodeTTLMin) * time.Minute)
	codeHash := s.hashVerificationCode(email, purpose, code)
	if err := s.Store.CreateEmailVerification(email, purpose, codeHash, expiresAt); err != nil {
		writeError(w, http.StatusInternalServerError, "保存验证码失败: "+err.Error())
		return
	}

	res, err := mailer.SendVerificationCode(emailCfg, email, purpose, code)
	if err != nil {
		errText := "邮件发送失败: " + err.Error()
		if res.Hint != "" {
			errText += "（" + res.Hint + "）"
		}
		writeError(w, http.StatusBadGateway, errText)
		return
	}

	msg := fmt.Sprintf("验证码已发送至 %s，%d 分钟内有效，请查收邮箱", email, emailCfg.CodeTTLMin)
	resp := map[string]any{
		"ok":           true,
		"message":      msg,
		"expiresInSec": emailCfg.CodeTTLMin * 60,
		"cooldownSec":  emailCfg.ResendSec,
		"devMode":      res.DevMode,
	}
	if res.DevMode {
		resp["message"] = fmt.Sprintf("当前服务器未启用 SMTP（开发演示模式），验证码已输出至服务器控制台（%d 分钟内有效）", emailCfg.CodeTTLMin)
		if emailCfg.DevEchoCode {
			resp["devCode"] = code
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) verifyEmailCode(email, purpose, code string) (int64, error) {
	code = strings.TrimSpace(code)
	if len(code) != 6 {
		return 0, errors.New("请输入 6 位邮箱验证码")
	}
	rec, err := s.Store.GetLatestEmailVerification(email, purpose)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			return 0, errors.New("未找到该邮箱的验证码，请先点击发送验证码")
		}
		return 0, errors.New("查询验证码失败")
	}
	if rec.Used {
		return 0, errors.New("该验证码已被使用，请重新发送")
	}
	if time.Now().UTC().After(rec.ExpiresAt) {
		return 0, errors.New("验证码已过期，请重新发送")
	}
	if rec.Attempts >= maxVerifyAttempts {
		return 0, errors.New("验证码错误次数过多已失效，请重新发送")
	}

	expectedHash := s.hashVerificationCode(email, purpose, code)
	if subtle.ConstantTimeCompare([]byte(rec.CodeHash), []byte(expectedHash)) != 1 {
		_ = s.Store.IncrementVerificationAttempts(rec.ID)
		remain := maxVerifyAttempts - rec.Attempts - 1
		if remain <= 0 {
			return 0, errors.New("验证码错误次数过多已失效，请重新发送")
		}
		return 0, fmt.Errorf("邮箱验证码错误（还可重试 %d 次）", remain)
	}
	return rec.ID, nil
}

// POST /api/auth/register/send-code
func (s *Server) handleSendRegisterCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req sendCodePayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	email, err := normalizeAndValidateEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if _, err := s.Store.GetUserByEmail(email); err == nil {
		writeError(w, http.StatusConflict, "该邮箱已被注册，可直接登录或找回密码")
		return
	}
	s.issueEmailCode(w, email, purposeRegister)
}

// POST /api/auth/register
func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req registerPayload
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
	email, err := normalizeAndValidateEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	if len(password) < 4 || len(password) > 64 {
		writeError(w, http.StatusBadRequest, "密码长度需为 4～64 个字符")
		return
	}

	// Verify 6-digit email code before creating account
	verifID, err := s.verifyEmailCode(email, purposeRegister, req.Code)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	if _, err := s.Store.GetUserByUsername(username); err == nil {
		writeError(w, http.StatusConflict, "用户名已存在，请换一个")
		return
	}
	if _, err := s.Store.GetUserByEmail(email); err == nil {
		writeError(w, http.StatusConflict, "该邮箱已被注册，请直接登录")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码加密失败")
		return
	}

	u, err := s.Store.CreateUserWithEmail(username, email, string(hash), "user", true)
	if err != nil {
		if errors.Is(err, db.ErrDuplicateEmail) {
			writeError(w, http.StatusConflict, "该邮箱已被注册，请直接登录")
			return
		}
		if errors.Is(err, db.ErrDuplicate) {
			writeError(w, http.StatusConflict, "用户名已存在，请换一个")
			return
		}
		writeError(w, http.StatusInternalServerError, "注册失败: "+err.Error())
		return
	}

	_ = s.Store.MarkVerificationUsed(verifID)
	logger.Info("auth", fmt.Sprintf("新玩家邮箱验证注册成功: %s (%s)", u.Username, u.Email), "")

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

// POST /api/auth/login (supports username OR verified email)
func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req loginPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	identifier := strings.TrimSpace(req.Username)
	u, err := s.Store.GetUserByUsernameOrEmail(identifier)
	if err != nil {
		writeError(w, http.StatusUnauthorized, "用户名/邮箱或密码错误")
		return
	}
	if u.Banned {
		writeError(w, http.StatusForbidden, "该账号已被管理员封禁")
		return
	}
	if err := bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(req.Password)); err != nil {
		writeError(w, http.StatusUnauthorized, "用户名/邮箱或密码错误")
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

// POST /api/auth/password/send-code
func (s *Server) handleSendPasswordResetCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req sendCodePayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	email, err := normalizeAndValidateEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	u, err := s.Store.GetUserByEmail(email)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "该邮箱尚未注册任何账号")
			return
		}
		writeError(w, http.StatusInternalServerError, "查询邮箱失败")
		return
	}
	if u.Banned {
		writeError(w, http.StatusForbidden, "该账号已被管理员封禁，无法重置密码")
		return
	}
	s.issueEmailCode(w, email, purposeResetPassword)
}

// POST /api/auth/password/reset
func (s *Server) handleResetPassword(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, "仅支持 POST")
		return
	}
	var req resetPasswordPayload
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	email, err := normalizeAndValidateEmail(req.Email)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	newPass := strings.TrimSpace(req.NewPassword)
	if len(newPass) < 4 || len(newPass) > 64 {
		writeError(w, http.StatusBadRequest, "新密码长度需为 4～64 个字符")
		return
	}

	u, err := s.Store.GetUserByEmail(email)
	if err != nil {
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "该邮箱尚未注册任何账号")
			return
		}
		writeError(w, http.StatusInternalServerError, "查询账号失败")
		return
	}
	if u.Banned {
		writeError(w, http.StatusForbidden, "该账号已被管理员封禁")
		return
	}

	verifID, err := s.verifyEmailCode(email, purposeResetPassword, req.Code)
	if err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(newPass), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "密码加密失败")
		return
	}
	if err := s.Store.UpdateUserPassword(u.ID, string(hash)); err != nil {
		writeError(w, http.StatusInternalServerError, "更新密码失败: "+err.Error())
		return
	}
	_ = s.Store.MarkVerificationUsed(verifID)
	logger.Info("auth", fmt.Sprintf("玩家通过邮箱验证码重置密码成功: %s (%s)", u.Username, u.Email), "")

	writeJSON(w, http.StatusOK, map[string]any{
		"ok":      true,
		"message": "密码重置成功，请使用新密码登录",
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
