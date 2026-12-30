package format

const shortUUIDLength = 10

// ShortUUID 返回用于展示的短 UUID，仅保留前 10 个字符。
// 当输入长度不足或等于 10 个字符时原样返回。
func ShortUUID(uuid string) string {
	runes := []rune(uuid)
	if len(runes) <= shortUUIDLength {
		return uuid
	}

	return string(runes[:shortUUIDLength])
}
