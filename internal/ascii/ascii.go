package ascii

func IsUpper(r rune) bool {
	return r >= 'A' && r <= 'Z'
}

func IsLower(r rune) bool {
	return r >= 'a' && r <= 'z'
}

func IsDigit(r rune) bool {
	return r >= '0' && r <= '9'
}

func IsLetter(r rune) bool {
	return IsUpper(r) || IsLower(r)
}

func IsAlphanumeric(r rune) bool {
	return IsLetter(r) || IsDigit(r)
}
