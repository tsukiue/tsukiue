package address

import (
	"fmt"
	"strings"
)

// 解析目标地址，转换成 user 和 host
func ParseTarget(address string) (user string, host string, err error) {
	before, after, found := strings.Cut(address, "@")
	if !found {
		return "", "", fmt.Errorf("invalid address: %s", address)
	}

	if err := ValidateUser(before); err != nil {
		return "", "", err
	}

	// host 里面不允许再出现 @
	if strings.Contains(after, "@") {
		return "", "", fmt.Errorf("address must contain exactly one '@'")
	}

	if err := ValidateHost(after); err != nil {
		return "", "", err
	}

	return before, after, nil
}
