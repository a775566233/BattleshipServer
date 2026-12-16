package mailer

import (
	"crypto/tls"
	"encoding/base64"
	"fmt"
	"log"
	"mime"
	"net"
	"net/smtp"
	"strings"
	"time"

	"BattleshipServer/internal/models"
)

// SendResult indicates whether the email was actually sent over SMTP or handled in local dev mode.
type SendResult struct {
	DevMode bool
}

// SendVerificationCode sends a 6-digit verification code for registration or password reset.
// If SMTP is disabled or smtpHost is empty, it logs the code clearly to server stdout (dev mode).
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
		log.Printf("[MAIL DEV] 未启用 SMTP，验证码已输出至控制台 | 用途=%s | 收件人=%s | 验证码=%s | 有效期=%d分钟",
			purpose, toEmail, code, cfg.CodeTTLMin)
		return SendResult{DevMode: true}, nil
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

	if err := SendHTML(cfg, toEmail, subject, htmlBody); err != nil {
		return SendResult{DevMode: false}, err
	}
	return SendResult{DevMode: false}, nil
}

// SendTestEmail sends a connectivity test email from the Admin Web Console.
func SendTestEmail(cfg models.EmailConfig, toEmail string) error {
	cfg = cfg.Normalize()
	if strings.TrimSpace(cfg.SMTPHost) == "" {
		return fmt.Errorf("请先填写 SMTP 服务器地址 (smtpHost)")
	}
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
	return SendHTML(cfg, toEmail, subject, htmlBody)
}

// SendHTML sends an HTML email via SMTP supporting both implicit SSL/TLS (465) and STARTTLS (587).
func SendHTML(cfg models.EmailConfig, toEmail, subject, htmlBody string) error {
	host := strings.TrimSpace(cfg.SMTPHost)
	port := cfg.SMTPPort
	if host == "" {
		return fmt.Errorf("SMTP 服务器地址为空")
	}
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
	if fromEmail == "" {
		return fmt.Errorf("发件人邮箱 (fromEmail / smtpUser) 不能为空")
	}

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
	// Fold base64 into 76-char RFC 2045 lines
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

	var client *smtp.Client
	if cfg.UseSSL {
		conn, err := tls.DialWithDialer(dialer, "tcp", addr, tlsCfg)
		if err != nil {
			return fmt.Errorf("连接 SMTP SSL (%s) 失败: %w", addr, err)
		}
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("创建 SMTP 客户端失败: %w", err)
		}
		client = c
	} else {
		conn, err := dialer.Dial("tcp", addr)
		if err != nil {
			return fmt.Errorf("连接 SMTP (%s) 失败: %w", addr, err)
		}
		_ = conn.SetDeadline(time.Now().Add(20 * time.Second))
		c, err := smtp.NewClient(conn, host)
		if err != nil {
			_ = conn.Close()
			return fmt.Errorf("创建 SMTP 客户端失败: %w", err)
		}
		if ok, _ := c.Extension("STARTTLS"); ok {
			if err := c.StartTLS(tlsCfg); err != nil {
				_ = c.Close()
				return fmt.Errorf("SMTP STARTTLS 握手失败: %w", err)
			}
		}
		client = c
	}
	defer client.Close()

	if strings.TrimSpace(cfg.SMTPUser) != "" {
		auth := smtp.PlainAuth("", strings.TrimSpace(cfg.SMTPUser), cfg.SMTPPass, host)
		if err := client.Auth(auth); err != nil {
			return fmt.Errorf("SMTP 身份认证失败（请检查邮箱账号与授权码）: %w", err)
		}
	}

	if err := client.Mail(fromEmail); err != nil {
		return fmt.Errorf("SMTP MAIL FROM 失败: %w", err)
	}
	if err := client.Rcpt(toEmail); err != nil {
		return fmt.Errorf("SMTP RCPT TO 失败: %w", err)
	}
	wc, err := client.Data()
	if err != nil {
		return fmt.Errorf("SMTP DATA 失败: %w", err)
	}
	if _, err := wc.Write([]byte(msg.String())); err != nil {
		_ = wc.Close()
		return fmt.Errorf("写入邮件内容失败: %w", err)
	}
	if err := wc.Close(); err != nil {
		return fmt.Errorf("提交邮件数据失败: %w", err)
	}
	_ = client.Quit()
	return nil
}
