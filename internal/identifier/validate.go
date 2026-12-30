package identifier

import (
	"fmt"
	"strings"
	"tsukiue/internal/ascii"
)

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
