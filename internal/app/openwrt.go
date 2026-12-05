package app

import (
	"os"
	"os/exec"
	"runtime"
)

// syncUCISafePath 把管理后台里修改的安全入口同步回 OpenWrt 的 UCI 配置，
// 让 LuCI「服务 → Gately」页面的设置项显示同一个值。非 OpenWrt 环境没有
// uci 或 /etc/config/gately 时直接跳过，不影响普通部署。
func syncUCISafePath(path string) {
	if runtime.GOOS != "linux" {
		return
	}
	if _, err := exec.LookPath("uci"); err != nil {
		return
	}
	if _, err := os.Stat("/etc/config/gately"); err != nil {
		return
	}
	if path == "" {
		_ = exec.Command("uci", "-q", "delete", "gately.main.safe_path").Run()
	} else {
		_ = exec.Command("uci", "-q", "set", "gately.main.safe_path="+path).Run()
	}
	_ = exec.Command("uci", "commit", "gately").Run()
}
