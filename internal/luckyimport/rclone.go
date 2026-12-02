package luckyimport

import "encoding/json"

// 本文件解析 Lucky 的 rclone 配置（lucky_rclone.lkcf）。
// 该配置以 RemoteList 为顶层字段，每项描述一个远程存储及其系统挂载选项。

// RCloneItem 是 Lucky rclone 配置中的一个远程存储。字段名按 Lucky 的原始拼写保留，
// 包括 HttpClienInsecureSkipVerify 与 SystemMount 中的拼写错误。
type RCloneItem struct {
	Key    string
	Type   string
	Enable bool
	Remark string
	Params struct {
		Proxy              string
		ProxyAddr          string
		ProxyUser          string
		ProxyPasswd        string
		AuthRedirect       string   `json:"auth_redirect"`
		BearerToken        string   `json:"bearer_token"`
		BearerTokenCommand string   `json:"bearer_token_command"`
		CaseInsensitive    bool     `json:"case_insensitive"`
		CaseSensitive      bool     `json:"case_sensitive"`
		CopyLinks          bool     `json:"copy_links"`
		Encoding           string   `json:"encoding"`
		Headers            []string `json:"headers"`
		Links              bool     `json:"links"`
		NextcloudChunkSize string   `json:"nextcloud_chunk_size"`
		PacerMinSleep      string   `json:"pacer_min_sleep"`
		Pass               string   `json:"pass"`
		SkipLinks          bool     `json:"skip_links"`
		TimeType           string   `json:"time_type"`
		UnixSocket         string   `json:"unix_socket"`
		URL                string   `json:"url"`
		User               string   `json:"user"`
		Vendor             string   `json:"vendor"`
	} `json:"Params"`
	SystemMount struct {
		Enable               bool
		ReadOnly             bool
		Root                 string
		OnleyCreateVFS       bool
		MountType            string
		MountPoint           string
		Label                string
		AllowOther           bool
		AllowNonEmpty        bool
		AllowRoot            bool
		DefaultPermissions   bool
		WriteBackCache       bool
		DirectIO             bool
		DebugFUSE            bool
		MaxReadAhead         string
		AttrTimeout          string
		DeviceName           string
		VolumeName           string
		CaseInsensitive      bool
		Daemon               bool
		DaemonWait           string
		DaemonTimeout        string
		AsyncRead            bool
		ExtraOptions         string
		ExtraFlags           string
		DirCacheTime         string
		PollInterval         string
		VFSCacheMode         string
		VFSCacheMaxAge       string
		VFSCacheMaxSize      string
		VFSCacheMinFree      string
		VFSCachePollInterval string
		VFSReadChunkSize     string
		VFSReadChunkLimit    string
		VFSReadChunkStreams  int
		VFSReadAhead         string
		VFSWriteWait         string
		VFSWriteBack         string
		VFSReadWait          string
		VFSLinks             bool
		VFSBlockNormDupes    bool
		VFSFastFingerprint   bool
		UID                  int
		GID                  int
		Umask                string
		FilePerms            string
		DirPerms             string
		LinkPerms            string
		VFSCaseInsensitive   bool
		NoChecksum           bool
		NoSeek               bool
		NoModTime            bool
		Refresh              bool
		UsedIsSize           bool
		DiskSpaceTotalSize   string
	} `json:"SystemMount"`
	HttpClienInsecureSkipVerify bool   `json:"HttpClienInsecureSkipVerify"`
	HttpClientProxyType         string `json:"HttpClientProxyType"`
	HttpClientProxyAddr         string `json:"HttpClientProxyAddr"`
	HttpClientProxyUser         string `json:"HttpClientProxyUser"`
	HttpClientProxyPassword     string `json:"HttpClientProxyPassword"`
}

// RCloneList 返回 rclone 远程列表；doc 不是 rclone 配置时 ok 为 false。
// RemoteList 是 lucky_rclone.lkcf 独有字段，可与其他使用 List 的 Lucky 配置区分。
func RCloneList(doc Document) (items []RCloneItem, ok bool, err error) {
	raw, has := doc["RemoteList"]
	if !has {
		return nil, false, nil
	}
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, true, err
	}
	return items, true, nil
}
