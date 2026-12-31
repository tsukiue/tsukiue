package identifier

import (
	"fmt"
	"strings"
	"tsukiue/internal/ascii"

	"github.com/google/uuid"
)

// ValidateName 保留完整 UUID 作为精确查询入口，避免用户指定的名称遮蔽它。
func ValidateName(id string) error {
	if err := Validate(id); err != nil {
		return err
	}

	if len(id) == 36 && uuid.Validate(id) == nil {
		return fmt.Errorf("ID cannot be a UUID")
	}

	return nil
}

// NameOrRandom 在首次创建时生成名称，重连和恢复时直接使用已保存的 ID。
func NameOrRandom(id string) (string, error) {
	if id == "" {
		return NewName(), nil
	}

	return id, ValidateName(id)
}

func Validate(id string) error {
	if id == "" {
		return fmt.Errorf("ID must not be empty")
	}

	if strings.HasPrefix(id, "-") || strings.HasSuffix(id, "-") {
		return fmt.Errorf("ID must not start or end with a hyphen: %q", id)
	}

	if len(id) > 64 {
		return fmt.Errorf("ID is too long: %q", id)
	}

	if len(id) < 6 {
		return fmt.Errorf("ID is too short: %q", id)
	}

	if strings.Contains(id, "--") {
		return fmt.Errorf("ID must not contain consecutive hyphens")
	}

	if strings.ContainsFunc(id, func(r rune) bool {
		return !(ascii.IsLower(r) || ascii.IsDigit(r) || r == '-')
	}) {
		return fmt.Errorf("ID must contain only lowercase ASCII letters, digits, and hyphens: %q", id)
	}

	return nil
}
