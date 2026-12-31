package buildinfo

import "os"

var (
	Version = "0.2.0"
	// BuildTime 由链接器注入，格式为 MMddHHmmss。
	BuildTime string
)

const Codename = "Borealis"

// 直接 go build 时，以可执行文件的修改时间近似构建时间。
func init() {
	if BuildTime != "" {
		return
	}
	path, err := os.Executable()
	if err != nil {
		return
	}
	if info, err := os.Stat(path); err == nil {
		BuildTime = info.ModTime().Local().Format("0102150405")
	}
}
