package media

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Save 复刻 DanmakuFileStore::save：
//  1. 过滤空 content（PHP !empty："" 与 "0"）；
//  2. 合并 文件 + 遗留行 + 新条目 去重（新条目最后出现 → 覆盖同键）；
//  3. JSON 数组 → gzip level 6 → 临时文件 + os.Rename 原子落盘；
//  4. 成功后 upsert danmaku_files（path 相对/绝对规则）并清理该 cid 遗留行；
//  5. 返回合并后总条数。
func (s *DanmakuStore) Save(ctx context.Context, cid int64, videoID *int64, items []DanmakuItem) (int, error) {
	filtered := make([]DanmakuItem, 0, len(items))
	for _, raw := range items {
		it := NormalizeDanmakuItem(raw)
		if it.Content == "" || it.Content == "0" {
			continue
		}
		filtered = append(filtered, it)
	}

	existing := s.Read(ctx, cid)
	legacyRows, err := s.LegacyRows(ctx, cid)
	if err != nil {
		return 0, err
	}
	combined := make([]DanmakuItem, 0, len(existing)+len(legacyRows)+len(filtered))
	combined = append(combined, existing...)
	combined = append(combined, legacyRows...)
	combined = append(combined, filtered...)
	merged := DedupeDanmakuItems(combined)

	payload, err := encodeDanmakuJSON(merged)
	if err != nil {
		return 0, fmt.Errorf("media: 弹幕序列化失败: %w", err)
	}
	absPath := s.FilePath(cid)
	if err := writeGzipFileAtomic(absPath, payload, DanmakuGzipLevel); err != nil {
		return 0, err
	}
	if s.index != nil {
		rec := DanmakuFileRecord{
			CID:       cid,
			VideoID:   videoID,
			Count:     int64(len(merged)),
			Path:      s.RelativePath(absPath),
			UpdatedAt: s.now(),
		}
		if err := s.index.UpsertDanmakuFile(ctx, rec); err != nil {
			return 0, fmt.Errorf("media: 更新 danmaku_files 失败: %w", err)
		}
	}
	if s.legacy != nil {
		if err := s.legacy.DeleteDanmakuLegacyRows(ctx, cid); err != nil {
			return 0, fmt.Errorf("media: 清理 danmaku 遗留行失败: %w", err)
		}
	}
	return len(merged), nil
}

// Delete 删除某 cid 的弹幕文件、索引行与遗留行（对齐 DanmakuFileStore::delete）。
func (s *DanmakuStore) Delete(ctx context.Context, cid int64) error {
	if err := os.Remove(s.FilePath(cid)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("media: 删除弹幕文件失败: %w", err)
	}
	if s.index != nil {
		if err := s.index.DeleteDanmakuFile(ctx, cid); err != nil {
			return fmt.Errorf("media: 删除 danmaku_files 失败: %w", err)
		}
	}
	if s.legacy != nil {
		if err := s.legacy.DeleteDanmakuLegacyRows(ctx, cid); err != nil {
			return fmt.Errorf("media: 删除 danmaku 遗留行失败: %w", err)
		}
	}
	return nil
}

// DeleteMany 批量删除多个 cid。
func (s *DanmakuStore) DeleteMany(ctx context.Context, cids []int64) error {
	for _, cid := range cids {
		if err := s.Delete(ctx, cid); err != nil {
			return err
		}
	}
	return nil
}

// writeGzipFileAtomic 以 gzip 压缩并原子落盘（同目录临时文件 + os.Rename）。
func writeGzipFileAtomic(path string, data []byte, level int) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("media: 创建弹幕目录失败: %w", err)
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, level)
	if err != nil {
		return fmt.Errorf("media: 初始化 gzip 失败: %w", err)
	}
	if _, err := zw.Write(data); err != nil {
		_ = zw.Close()
		return fmt.Errorf("media: gzip 压缩失败: %w", err)
	}
	if err := zw.Close(); err != nil {
		return fmt.Errorf("media: gzip 关闭失败: %w", err)
	}

	tmp, err := os.CreateTemp(dir, filepath.Base(path)+".tmp-*")
	if err != nil {
		return fmt.Errorf("media: 创建弹幕临时文件失败: %w", err)
	}
	tmpName := tmp.Name()
	if _, err := tmp.Write(buf.Bytes()); err != nil {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
		return fmt.Errorf("media: 写入弹幕临时文件失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("media: 关闭弹幕临时文件失败: %w", err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("media: 弹幕文件写入失败: %s: %w", path, err)
	}
	return nil
}
