package mailer

import (
	"crypto/tls"
	"encoding/base64"
	"errors"
	"fmt"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"

	"BattleshipServer/internal/logger"
	"BattleshipServer/internal/models"
)

// SendResult captures whether dev mode was used, full step-by-step SMTP trace, and optional troubleshooting hint.
type SendResult struct {
	DevMode bool     `json:"devMode"`
	Trace   []string `json:"trace"`
	Hint    string   `json:"hint,omitempty"`
}

// loginAuth implements SMTP AUTH LOGIN (required by some QQ/Enterprise/Outlook/Exchange servers).
type loginAuth struct {
	username, password string
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	return "LOGIN", []byte{}, nil
}

func (a *loginAuth) Next(fromServer []byte, more bool) ([]byte, error) {
	if more {
		prompt := strings.ToLower(strings.TrimSpace(string(fromServer)))
		switch {
		case strings.Contains(prompt, "username"):
			return []byte(a.username), nil
		case strings.Contains(prompt, "password"):
			return []byte(a.password), nil
		default:
			return nil, fmt.Errorf("未知的 AUTH LOGIN 质询: %s", string(fromServer))
		}
	}
	return nil, nil
}

func tlsVersionName(v uint16) string {
	switch v {
	case tls.VersionTLS13:
		return "TLS 1.3"
	case tls.VersionTLS12:
		return "TLS 1.2"
	case tls.VersionTLS11:
		return "TLS 1.1"
	case tls.VersionTLS10:
		return "TLS 1.0"
	default:
		return fmt.Sprintf("0x%x", v)
	}
}

func diagnoseSMTPError(cfg models.EmailConfig, err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	if cfg.SMTPPort == 465 && !cfg.UseSSL && (strings.Contains(msg, "eof") || strings.Contains(msg, "timeout") || strings.Contains(msg, "closed")) {
		return "端口 465 通常使用隐式 SSL/TLS，请勾选「使用隐式 SSL/TLS」后重试。"
	}
	if cfg.SMTPPort == 587 && cfg.UseSSL && (strings.Contains(msg, "first record does not look like a tls handshake") || strings.Contains(msg, "tls")) {
		return "端口 587 通常使用 STARTTLS 明文升级，请取消勾选「使用隐式 SSL/TLS」后重试。"
	}
	if strings.Contains(msg, "first record does not look like a tls handshake") {
		return "目标端口返回了明文 SMTP 响应而非 SSL 握手，请取消勾选「使用隐式 SSL/TLS」或将端口改为 465。"
	}
	if strings.Contains(msg, "535") || strings.Contains(msg, "authentication") || strings.Contains(msg, "auth") && strings.Contains(msg, "fail") {
		return "SMTP 认证失败（535）。QQ/163/阿里云等邮箱请使用「客户端授权码」而非网页登录密码，并确认已在邮箱网页端开启 SMTP 服务。"
	}
	if strings.Contains(msg, "501") || strings.Contains(msg, "553") || strings.Contains(msg, "same as authorization") || strings.Contains(msg, "mail from") {
		return "发件人地址 (From Email) 必须与 SMTP 登录账号一致，建议将发件人邮箱留空或填成与 SMTP 账号完全一致。"
	}
	if strings.Contains(msg, "no such host") || strings.Contains(msg, "dns") {
		return "SMTP 域名无法解析，请检查服务器地址拼写以及当前机器的网络与 DNS 设置。"
	}
	if strings.Contains(msg, "connection refused") || strings.Contains(msg, "i/o timeout") || strings.Contains(msg, "actively refused") {
		return "连接超时或被拒绝，请检查 SMTP 地址/端口是否正确，以及防火墙或云主机安全组是否放行 465/587 出站端口（多数云厂商封禁 25 端口）。"
	}
	if strings.Contains(msg, "certificate") || strings.Contains(msg, "x509") {
		return "TLS 证书校验失败，请确认 SMTP 主机名与证书域名一致（勿用 IP 代替官方域名）。"
	}
	return "请展开上方逐步握手日志检查报错环节，确认主机、端口、SSL/STARTTLS 模式、账号与授权码是否正确。"
}

// SendVerificationCode sends a 6-digit verification code for registration or password reset.
// If SMTP is disabled or smtpHost is empty, it logs the code clearly to server stdout & log viewer (dev mode).
func SendVerificationCode(cfg models.EmailConfig, toEmail, purpose, code string) (SendResult, error) {
	cfg = cfg.Normalize()

	var subject, title, desc string
	switch purpose {
	case "register":
		subject = "【舰队对决】注册邮箱验证码"
		title = "欢迎注册《舰队对决》账号"
		desc = "您正在注册《舰队对决》服务器账号，请在页面中输入下方 6 位邮箱验证码完成验证："
	case "reset_password":
		subject = "【舰队对决】重置密码验证码"
		title = "《舰队对决》账号密码重置"
		desc = "您正在申请通过邮箱重置登录密码，请在页面中输入下方 6 位验证码（若非本人操作，请忽略此邮件）："
	default:
		subject = "【舰队对决】邮箱验证码"
		title = "《舰队对决》安全验证"
		desc = "您的 6 位邮箱验证码如下："
	}

	if !cfg.Enabled || strings.TrimSpace(cfg.SMTPHost) == "" {
		detail := fmt.Sprintf("用途=%s | 收件人=%s | 验证码=%s | 有效期=%d分钟（当前未启用真实 SMTP，处于开发演示模式）",
			purpose, toEmail, code, cfg.CodeTTLMin)
		logger.Info("smtp", fmt.Sprintf("[开发演示模式] 生成验证码 -> %s (%s)", toEmail, purpose), detail)
		return SendResult{
			DevMode: true,
			Trace:   []string{"[DEV] 未启用真实 SMTP，验证码已记录至控制台与日志中心"},
		}, nil
	}

	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<body style="margin:0;padding:24px;background:#091524;font-family:'PingFang SC','Microsoft YaHei',sans-serif;color:#e6f0fa;">
  <div style="max-width:520px;margin:0 auto;background:#0e2136;border:1px solid #2b4c6f;border-radius:12px;padding:26px 28px;">
    <div style="font-size:19px;font-weight:800;color:#7dd3fc;margin-bottom:10px;">⚓ %s</div>
    <p style="font-size:14px;line-height:1.7;color:#cfe2f5;margin:0 0 18px;">%s</p>
    <div style="background:#07111d;border:1px solid #38bdf8;border-radius:10px;padding:16px;text-align:center;margin-bottom:18px;">
      <span style="font-size:32px;font-weight:900;letter-spacing:8px;color:#fde68a;font-family:monospace;">%s</span>
    </div>
    <p style="font-size:12.5px;color:#8aa8c4;line-height:1.6;margin:0;">
      验证码有效期为 <strong>%d 分钟</strong>，且仅可使用一次。请勿将验证码泄露给他人。
    </p>
  </div>
</body>
</html>`, title, desc, code, cfg.CodeTTLMin)

	return SendHTML(cfg, toEmail, subject, htmlBody, purpose)
}

// SendTestEmail sends a connectivity test email from the Admin Web Console with full diagnostic trace.
func SendTestEmail(cfg models.EmailConfig, toEmail string) (SendResult, error) {
	cfg = cfg.Normalize()
	subject := "【舰队对决】SMTP 邮件服务测试成功"
	htmlBody := fmt.Sprintf(`<!DOCTYPE html>
<html lang="zh-CN">
<body style="margin:0;padding:24px;background:#091524;font-family:'PingFang SC','Microsoft YaHei',sans-serif;color:#e6f0fa;">
  <div style="max-width:520px;margin:0 auto;background:#0e2136;border:1px solid #2b4c6f;border-radius:12px;padding:24px 28px;">
    <div style="font-size:18px;font-weight:800;color:#4ade80;margin-bottom:10px;">✅ 《舰队对决》SMTP 发信配置测试成功</div>
    <p style="font-size:14px;line-height:1.7;color:#cfe2f5;">
      当前服务器 SMTP 发信通道工作正常，可用于玩家注册邮箱验证及邮箱重置密码。<br/>
      发送时间：%s
    </p>
  </div>
</body>
</html>`, time.Now().Format("2006-01-02 15:04:05"))
	return SendHTML(cfg, toEmail, subject, htmlBody, "test")
}

// SendHTML sends an HTML email via SMTP with step-by-step tracing, supporting 465 SSL/TLS, 587 STARTTLS, AUTH PLAIN & AUTH LOGIN.
func SendHTML(cfg models.EmailConfig, toEmail, subject, htmlBody, purpose string) (SendResult, error) {
	cfg = cfg.Normalize()
	startAll := time.Now()
	trace := make([]string, 0, 14)
	addStep := func(format string, args ...any) {
		elapsed := time.Since(startAll).Milliseconds()
		trace = append(trace, fmt.Sprintf("[+%dms] %s", elapsed, fmt.Sprintf(format, args...)))
	}

	host := strings.TrimSpace(cfg.SMTPHost)
	port := cfg.SMTPPort
	if port <= 0 {
		if cfg.UseSSL {
			port = 465
		} else {
			port = 587
		}
	}
	fromEmail := strings.TrimSpace(cfg.FromEmail)
	if fromEmail == "" {
		fromEmail = strings.TrimSpace(cfg.SMTPUser)
	}
	modeLabel := "STARTTLS/明文"
	if cfg.UseSSL {
		modeLabel = "隐式 SSL/TLS"
	}

	addStep("准备发信 | 用途=%s | 目标=%s:%d (%s) | 账号=%s | 发件人=%s | 收件人=%s | 密码已填=%v",
		purpose, host, port, modeLabel, cfg.SMTPUser, fromEmail, toEmail, cfg.SMTPPass != "")

	fail := func(stepErr error) (SendResult, error) {
		hint := diagnoseSMTPError(cfg, stepErr)
		addStep("❌ 失败: %v", stepErr)
		if hint != "" {
			addStep("💡 排查建议: %s", hint)
		}
		logger.Error("smtp",
			fmt.Sprintf("SMTP 发信失败 (%s -> %s via %s:%d): %v", purpose, toEmail, host, port, stepErr),
			strings.Join(trace, "\n"),
		)
		return SendResult{DevMode: false, Trace: trace, Hint: hint}, stepErr
	}

	if host == "" {
		return fail(errors.New("SMTP 服务器地址 (smtpHost) 为空"))
	}
	if fromEmail == "" {
		return fail(errors.New("发件人邮箱 (fromEmail / smtpUser) 不能为空"))
	}

	// Step 1: DNS lookup for clear diagnostics
	addStep("步骤 1/6: 正在解析 DNS -> %s", host)
	addrs, dnsErr := net.LookupHost(host)
	if dnsErr != nil {
		return fail(fmt.Errorf("DNS 解析 %s 失败: %w", host, dnsErr))
	}
	addStep("DNS 解析成功 -> %s", strings.Join(addrs, ", "))

	// Build RFC 5322 + base64 UTF-8 HTML payload
	fromHeader := fromEmail
	if name := strings.TrimSpace(cfg.FromName); name != "" {
		fromHeader = fmt.Sprintf("%s <%s>", mime.BEncoding.Encode("UTF-8", name), fromEmail)
	}
	encodedSubject := mime.BEncoding.Encode("UTF-8", subject)
	b64Body := base64.StdEncoding.EncodeToString([]byte(htmlBody))

	var msg strings.Builder
	msg.WriteString("From: " + fromHeader + "\r\n")
	msg.WriteString("To: " + toEmail + "\r\n")
	msg.WriteString("Subject: " + encodedSubject + "\r\n")
	msg.WriteString("Date: " + time.Now().Format(time.RFC1123Z) + "\r\n")
	msg.WriteString("MIME-Version: 1.0\r\n")
	msg.WriteString("Content-Type: text/html; charset=UTF-8\r\n")
	msg.WriteString("Content-Transfer-Encoding: base64\r\n")
	msg.WriteString("\r\n")
	for i := 0; i < len(b64Body); i += 76 {
		end := i + 76
		if end > len(b64Body) {
			end = len(b64Body)
		}
		msg.WriteString(b64Body[i:end] + "\r\n")
	}

	addr := fmt.Sprintf("%s:%d", host, port)
	tlsCfg := &tls.Config{ServerName: host, MinVersion: tls.VersionTLS12}
	dialer := &net.Dialer{Timeout: 12 * time.Second}

	// Step 2: Establish TCP / TLS connection & SMTP handshake
	var client *smtp.Client
	if cfg.UseSSL {
		addStep("步骤 2/6: 正在建立隐式 SSL/TLS 连接 -> %s", addr)
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
		if err != nil {
			return fail(fmt.Errorf("连接 SMTP SSL (%s) 失败: %w", addr, err))
		}
		st := conn.ConnectionState()
		addStep("TLS 握手成功 (%s)", tlsVersionName(st.Version))
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return fail(fmt.Errorf("读取 SMTP 服务端欢迎语失败: %w", err))
		}
		client = c
	} else {
		addStep("步骤 2/6: 正在建立 TCP 连接 -> %s", addr)
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return fail(fmt.Errorf("连接 SMTP (%s) 失败: %w", addr, err))
		}
		addStep("TCP 连接成功，等待 SMTP 服务端欢迎语...")
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return fail(fmt.Errorf("读取 SMTP 服务端欢迎语失败: %w", err))
		}
		if ok, _ := c.Extension("STARTTLS"); ok {
			addStep("服务端支持 STARTTLS，正在升级加密通道...")
			if err := c.StartTLS(tlsCfg); err != nil {
				_ = c.Close()
				return fail(fmt.Errorf("SMTP STARTTLS 握手失败: %w", err))
			}
			addStep("STARTTLS 加密升级成功")
		} else {
			addStep("服务端未声明 STARTTLS，将使用当前明文连接继续")
		}
		client = c
	}
	defer client.Close()

	// Step 3: SMTP AUTH (supports both PLAIN and LOGIN)
	_, authExt := client.Extension("AUTH")
	addStep("步骤 3/6: 服务端支持 AUTH 方式=[%s]", authExt)
	if strings.TrimSpace(cfg.SMTPUser) != "" {
		user := strings.TrimSpace(cfg.SMTPUser)
		upperAuth := strings.ToUpper(authExt)
		var authErr error
		if strings.Contains(upperAuth, "PLAIN") || upperAuth == "" {
			addStep("尝试 AUTH PLAIN 认证 (账号=%s)...", user)
			authErr = client.Auth(smtp.PlainAuth("", user, cfg.SMTPPass, host))
			if authErr != nil && strings.Contains(upperAuth, "LOGIN") {
				addStep("AUTH PLAIN 失败 (%v)，自动回退尝试 AUTH LOGIN...", authErr)
				authErr = client.Auth(&loginAuth{username: user, password: cfg.SMTPPass})
			}
		} else if strings.Contains(upperAuth, "LOGIN") {
			addStep("尝试 AUTH LOGIN 认证 (账号=%s)...", user)
			authErr = client.Auth(&loginAuth{username: user, password: cfg.SMTPPass})
		} else {
			addStep("尝试默认 AUTH PLAIN 认证 (账号=%s)...", user)
			authErr = client.Auth(smtp.PlainAuth("", user, cfg.SMTPPass, host))
		}
		if authErr != nil {
			return fail(fmt.Errorf("SMTP 身份认证失败: %w", authErr))
		}
		addStep("SMTP 身份认证成功")
	} else {
		addStep("未填写 SMTP 账号，跳过 AUTH 认证")
	}

	// Step 4: MAIL FROM
	addStep("步骤 4/6: 发送 MAIL FROM:<%s>", fromEmail)
	if err := client.Mail(fromEmail); err != nil {
		return fail(fmt.Errorf("SMTP MAIL FROM 失败: %w", err))
	}

	// Step 5: RCPT TO
	addStep("步骤 5/6: 发送 RCPT TO:<%s>", toEmail)
	if err := client.Rcpt(toEmail); err != nil {
		return fail(fmt.Errorf("SMTP RCPT TO 失败: %w", err))
	}

	// Step 6: DATA & QUIT
	addStep("步骤 6/6: 正在传输邮件正文 (DATA)...")
	wc, err := client.Data()
	if err != nil {
		return fail(fmt.Errorf("SMTP DATA 命令失败: %w", err))
	}
	if _, err := wc.Write([]byte(msg.String())); err != nil {
		_ = wc.Close()
		return fail(fmt.Errorf("写入邮件正文失败: %w", err))
	}
	if err := wc.Close(); err != nil {
		return fail(fmt.Errorf("提交邮件数据失败: %w", err))
	}
	_ = client.Quit()
	addStep("✅ 邮件已成功投递至 %s（总耗时 %dms）", toEmail, time.Since(startAll).Milliseconds())

	logger.Info("smtp",
		fmt.Sprintf("SMTP 发信成功 (%s -> %s via %s:%d, %dms)", purpose, toEmail, host, port, time.Since(startAll).Milliseconds()),
		strings.Join(trace, "\n"),
	)
	return SendResult{DevMode: false, Trace: trace}, nil
}
