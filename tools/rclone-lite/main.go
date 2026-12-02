// rclone-lite 只保留 Gately 需要的后端与命令，作为内置 rclone 编译进 Gately。
// 保留 webdav/local 后端与 mount/version 命令；其余由 Gately 的在线安装器提供完整版替换。
package main

import (
	_ "github.com/rclone/rclone/backend/local"
	_ "github.com/rclone/rclone/backend/webdav"
	"github.com/rclone/rclone/cmd"
	_ "github.com/rclone/rclone/cmd/mount"
	_ "github.com/rclone/rclone/cmd/version"
)

func main() {
	cmd.Main()
}
