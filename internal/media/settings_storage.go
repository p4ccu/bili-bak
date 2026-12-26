package media

import (
	"context"
	"errors"

	"github.com/p4ccu/bili-bak/internal/storage"
)

// StorageFilterSource 适配只读的 storage.SettingsRepo（JSON 解码由 SettingsRepo 完成）。
type StorageFilterSource struct {
	Repo *storage.SettingsRepo
}

// GetSetting 读取单个 setting 的 JSON 解码值。
func (s StorageFilterSource) GetSetting(ctx context.Context, key string) (any, bool, error) {
	if s.Repo == nil {
		return nil, false, errors.New("media: SettingsRepo 未初始化")
	}
	return s.Repo.Get(ctx, storage.SettingKey(key))
}

// IsMultiPartitionEnabled 严格判断 multi_partition_download_enabled 是否为 "on"
// （DownloadFilterService::isMultiPEnabled 语义；调用方需先应用缺省值 "on"）。
func IsMultiPartitionEnabled(settingValue string) bool {
	return settingValue == "on"
}

// IsHumanReadableNameEnabled 严格判断 human_readable_name_enabled 是否为 "on"
// （仅决定定时任务是否执行，不改变基础下载路径）。
func IsHumanReadableNameEnabled(settingValue string) bool {
	return settingValue == "on"
}

// IsTranscodeVideoEnabled 严格判断 transcode_video_enabled 是否为 "on"。
func IsTranscodeVideoEnabled(settingValue string) bool {
	return settingValue == "on"
}
