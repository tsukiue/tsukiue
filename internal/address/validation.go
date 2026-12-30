package address

import (
	"fmt"
	"net/netip"
	"strings"
	"unicode"
)

// ValidateUser 校验目标用户名是否合法：不能为空，且不能包含空白字符或控制字符。
func ValidateUser(user string) error {
	if user == "" {
		return fmt.Errorf("user must not be empty")
	}

	if strings.ContainsFunc(user, unicode.IsSpace) {
		return fmt.Errorf("user must not contain whitespace")
	}

	if strings.ContainsFunc(user, unicode.IsControl) {
		return fmt.Errorf("user must not contain control characters")
	}

	return nil
}

// ValidateHost 校验目标主机是否合法（支持合法 IP 地址或符合规范的 Hostname）。
func ValidateHost(host string) error {
	if host == "" {
		return fmt.Errorf("host must not be empty")
	}

	if strings.ContainsFunc(host, unicode.IsSpace) {
		return fmt.Errorf("host must not contain whitespace")
	}

	if strings.ContainsFunc(host, unicode.IsControl) {
		return fmt.Errorf("host must not contain control characters")
	}

	// 合法 IP 直接通过，否则按 Hostname 校验，避免 999.999.999.999 这类非法 IP 漏过
	if _, err := netip.ParseAddr(host); err == nil {
		return nil
	}

	return validateHostname(host)
}

// 检查端口是否合法
// 端口范围：1 ~ 65535
func ValidatePort(port int) error {
	if port < 1 || port > 65535 {
		return fmt.Errorf("port %v is outside the range 1-65535", port)
	}

	return nil
}

// 校验是不是 Hostname
func validateHostname(hostname string) error {
	// hasOtherChar 为 false 表示只由数字和 `.` 组成，视为疑似 ipv4
	// 配合 Contains(".") 拦住 127.999.0.1 这类非法 IP 被当作域名通过
	hasOtherChar := strings.ContainsFunc(hostname, func(r rune) bool {
		return !(r >= '0' && r <= '9' || r == '.')
	})

	if strings.Contains(hostname, ".") && !hasOtherChar {
		return fmt.Errorf("invalid hostname: %q", hostname)
	}

	hostname = strings.TrimSuffix(hostname, ".")

	// Hostname 长度不允许超过 253
	if len(hostname) > 253 {
		return fmt.Errorf("invalid hostname length")
	}

	// 按 `.` 拆解 Label：
	for label := range strings.SplitSeq(hostname, ".") {
		// 单个 Label 长度范围是 1 - 63
		if len(label) < 1 || len(label) > 63 {
			return fmt.Errorf("invalid hostname label: %q", label)
		}

		// `-` 不允许出现在开头、结尾
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return fmt.Errorf("invalid hostname label: %q", label)
		}

		// Label 只允许由英文、数字和 `-` 组成
		if strings.ContainsFunc(label, func(r rune) bool {
			return !isValidHostnameChar(r)
		}) {
			return fmt.Errorf("invalid hostname label: %q", label)
		}
	}

	return nil
}

func isValidHostnameChar(r rune) bool {
	return (r >= 'a' && r <= 'z') ||
		(r >= 'A' && r <= 'Z') ||
		(r >= '0' && r <= '9') ||
		r == '-'
}
