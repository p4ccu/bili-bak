package service

import (
	"database/sql"
	"strings"
)

// nullableStringPtr 将 sql.NullString 转成 *string（无效值返回 nil）。
func nullableStringPtr(ns sql.NullString) *string {
	if !ns.Valid {
		return nil
	}
	v := ns.String
	return &v
}

// buildStorageURL 拼接带子路径前缀的公开存储地址（basePath 为空时为根部署 /storage/...）。
func buildStorageURL(basePath, relPath string) string {
	rel := strings.TrimLeft(relPath, "/")
	if basePath == "" {
		return "/storage/" + rel
	}
	return basePath + "/storage/" + rel
}
