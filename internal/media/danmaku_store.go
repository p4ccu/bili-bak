package media

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/p4ccu/bili-bak/internal/logger"
)

// DanmakuFileRecord 是 danmaku_files 表的一行（cid 主键，无 created_at）。
type DanmakuFileRecord struct {
	CID       int64
	VideoID   *int64
	Count     int64
	Path      string
	UpdatedAt time.Time
}

// DanmakuFileIndex 抽象 danmaku_files 索引读写（由 SQLDanmakuIndex 或测试替身实现）。
type DanmakuFileIndex interface {
	UpsertDanmakuFile(ctx context.Context, rec DanmakuFileRecord) error
	DeleteDanmakuFile(ctx context.Context, cid int64) error
}

// DanmakuLegacySource 抽象主库 danmaku 遗留表（仅作读取兜底与写后自迁移清理）。
type DanmakuLegacySource interface {
	DanmakuLegacyRows(ctx context.Context, cid int64) ([]DanmakuItem, error)
	DeleteDanmakuLegacyRows(ctx context.Context, cid int64) error
}

// DanmakuStoreOptions 是磁盘弹幕存储依赖。
type DanmakuStoreOptions struct {
	BasePath   string // DANMAKU_PATH；空则 PublicRoot/danmaku
	PublicRoot string // storage/app/public
	Index      DanmakuFileIndex
	Legacy     DanmakuLegacySource
	Logger     *logger.Logger
	Now        func() time.Time
}

// DanmakuStore 实现 {cid}.json.gz 原子落盘、去重、索引更新与旧表兜底读取。
type DanmakuStore struct {
	basePath   string
	publicRoot string
	index      DanmakuFileIndex
	legacy     DanmakuLegacySource
	log        *logger.Logger
	now        func() time.Time
}

// NewDanmakuStore 构造磁盘弹幕存储。
func NewDanmakuStore(opts DanmakuStoreOptions) *DanmakuStore {
	base := strings.TrimSpace(opts.BasePath)
	public := strings.TrimSpace(opts.PublicRoot)
	if base == "" {
		if public == "" {
			base = filepath.Join("storage", "app", "public", DanmakuDirName)
		} else {
			base = filepath.Join(public, DanmakuDirName)
		}
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &DanmakuStore{
		basePath:   base,
		publicRoot: public,
		index:      opts.Index,
		legacy:     opts.Legacy,
		log:        opts.Logger,
		now:        now,
	}
}

// BasePath 返回弹幕文件根目录。
func (s *DanmakuStore) BasePath() string { return s.basePath }

// FilePath 返回某 cid 的弹幕文件路径：{basePath}/{cid}.json.gz。
func (s *DanmakuStore) FilePath(cid int64) string {
	return DanmakuFilePath(s.basePath, cid)
}

// RelativePath 返回写入 danmaku_files.path 的值（相对 storage/app/public 或绝对路径）。
func (s *DanmakuStore) RelativePath(absPath string) string {
	return DanmakuRelativePath(s.publicRoot, absPath)
}

// Exists 判断某 cid 的弹幕文件是否存在。
func (s *DanmakuStore) Exists(cid int64) bool {
	_, err := os.Stat(s.FilePath(cid))
	return err == nil
}

func (s *DanmakuStore) logError(msg string, args ...any) {
	if s != nil && s.log != nil {
		s.log.Error(msg, args...)
	}
}

// Read 读取文件条目（文件缺失/解压失败/内容损坏 → 记日志并返回空切片）。
// 兼容首字节非 gzip（0x1f 0x8b）的明文 JSON；不读取 danmaku_files.path（由 BasePath+cid 推导）。
func (s *DanmakuStore) Read(ctx context.Context, cid int64) []DanmakuItem {
	_ = ctx
	path := s.FilePath(cid)
	raw, err := os.ReadFile(path)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			s.logError("[弹幕存储] 弹幕文件读取失败", "cid", cid, "path", path, "error", err)
		}
		return make([]DanmakuItem, 0)
	}
	payload := raw
	if len(raw) >= 2 && raw[0] == 0x1f && raw[1] == 0x8b {
		zr, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			s.logError("[弹幕存储] 弹幕文件解压失败", "cid", cid, "path", path, "error", err)
			return make([]DanmakuItem, 0)
		}
		unzipped, readErr := io.ReadAll(zr)
		closeErr := zr.Close()
		if readErr != nil || closeErr != nil {
			s.logError("[弹幕存储] 弹幕文件解压失败", "cid", cid, "path", path)
			return make([]DanmakuItem, 0)
		}
		payload = unzipped
	}
	items, ok := decodeDanmakuPayload(payload)
	if !ok {
		s.logError("[弹幕存储] 弹幕文件内容损坏", "cid", cid, "path", path)
		return make([]DanmakuItem, 0)
	}
	return items
}

// LegacyRows 读取 danmaku 遗留表该 cid 的行（无遗留源时返回空）。
func (s *DanmakuStore) LegacyRows(ctx context.Context, cid int64) ([]DanmakuItem, error) {
	if s.legacy == nil {
		return make([]DanmakuItem, 0), nil
	}
	rows, err := s.legacy.DanmakuLegacyRows(ctx, cid)
	if err != nil {
		return nil, fmt.Errorf("media: 读取 danmaku 遗留行失败: %w", err)
	}
	out := make([]DanmakuItem, 0, len(rows))
	for _, row := range rows {
		out = append(out, NormalizeDanmakuItem(row))
	}
	return out, nil
}

// Merged 复刻 DanmakuFileStore::merged：文件优先 + danmaku 遗留行兜底，按去重键合并
// （后出现覆盖先出现；因此遗留行覆盖同键文件行，与 PHP array_merge(file, legacy) 一致）。
func (s *DanmakuStore) Merged(ctx context.Context, cid int64) ([]DanmakuItem, error) {
	fileItems := s.Read(ctx, cid)
	legacyRows, err := s.LegacyRows(ctx, cid)
	if err != nil {
		return nil, err
	}
	all := make([]DanmakuItem, 0, len(fileItems)+len(legacyRows))
	all = append(all, fileItems...)
	all = append(all, legacyRows...)
	return DedupeDanmakuItems(all), nil
}
