// Package storage 管理双 SQLite 数据库连接池、评论库分库路由、时间兼容层与 settings 仓库。
package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const (
	readPoolMaxOpenConns  = 6
	writePoolMaxOpenConns = 1
	poolPingTimeout       = 8 * time.Second
)

// DBConfig 是双库连接池所需路径（由 internal/config 转换而来）。
type DBConfig struct {
	MainPath     string
	CommentsPath string // 空则由主库同目录 comments.sqlite 推导
	MarkerPath   string // 空则由主库同目录 comments-db-split.json 推导
}

// DBManager 持有主库与评论库各自的读写连接池，并负责 comments-db-split.json 存在性路由。
type DBManager struct {
	mainPath     string
	commentsPath string
	markerPath   string

	mainWrite *sql.DB
	mainRead  *sql.DB

	commentMu      sync.Mutex
	commentOpened  bool
	commentWrite   *sql.DB
	commentRead    *sql.DB
	lastCommentErr error

	splitMu      sync.RWMutex
	splitActive  bool
	splitChecked bool
}

// NewDBManager 打开主库读写池（WAL + busy_timeout=5000 + synchronous=NORMAL + foreign_keys=1）。
// 主库文件必须已存在：严禁隐式创建空库造成“假数据库”与数据破坏。
// 评论库按需打开（仅当拆分标记存在且调用 Comment*DB 时）。
func NewDBManager(cfg DBConfig) (*DBManager, error) {
	mainPath, err := normalizePath(cfg.MainPath)
	if err != nil {
		return nil, fmt.Errorf("storage: 主库路径无效（DB_DATABASE）: %w", err)
	}
	info, err := os.Stat(mainPath)
	if err != nil {
		return nil, fmt.Errorf("storage: 主库不可访问 %s: %w", mainPath, err)
	}
	if info.IsDir() {
		return nil, fmt.Errorf("storage: 主库路径是目录 %s", mainPath)
	}

	mainDir := filepath.Dir(mainPath)
	commentsPath := strings.TrimSpace(cfg.CommentsPath)
	if commentsPath == "" {
		commentsPath = filepath.Join(mainDir, "comments.sqlite")
	}
	commentsPath, err = normalizePath(commentsPath)
	if err != nil {
		return nil, fmt.Errorf("storage: 评论库路径无效（COMMENTS_DB_DATABASE）: %w", err)
	}
	markerPath := strings.TrimSpace(cfg.MarkerPath)
	if markerPath == "" {
		markerPath = filepath.Join(mainDir, "comments-db-split.json")
	}
	markerPath, err = normalizePath(markerPath)
	if err != nil {
		return nil, fmt.Errorf("storage: 拆分标记路径无效（COMMENTS_DB_MARKER）: %w", err)
	}

	mainWrite, err := openPool(mainPath, true, true)
	if err != nil {
		return nil, fmt.Errorf("storage: 打开主库写连接池失败: %w", err)
	}
	mainRead, err := openPool(mainPath, true, false)
	if err != nil {
		_ = mainWrite.Close()
		return nil, fmt.Errorf("storage: 打开主库读连接池失败: %w", err)
	}

	m := &DBManager{
		mainPath:     mainPath,
		commentsPath: commentsPath,
		markerPath:   markerPath,
		mainWrite:    mainWrite,
		mainRead:     mainRead,
	}
	if _, err := m.RefreshSplitState(); err != nil {
		_ = m.Close()
		return nil, err
	}
	return m, nil
}

func normalizePath(p string) (string, error) {
	p = strings.TrimSpace(p)
	if p == "" {
		return "", errors.New("路径为空")
	}
	return filepath.Abs(p)
}

// openPool 构造单读写用途的 *sql.DB：
//   - write 池 MaxOpenConns(1) + `_txlock=immediate`（避免写事务升级锁冲突）；
//   - read 池 MaxOpenConns(6) + `query_only=1`（只读兜底，绝不执行写语义 PRAGMA）；
//   - 所有 PRAGMA 通过 DSN `_pragma=` 在每个新连接上执行（只读/多连接均生效）。
func openPool(path string, foreignKeys, write bool) (*sql.DB, error) {
	db, err := sql.Open("sqlite", buildDSN(path, foreignKeys, write))
	if err != nil {
		return nil, err
	}
	if write {
		db.SetMaxOpenConns(writePoolMaxOpenConns)
		db.SetMaxIdleConns(writePoolMaxOpenConns)
	} else {
		db.SetMaxOpenConns(readPoolMaxOpenConns)
		db.SetMaxIdleConns(readPoolMaxOpenConns)
	}
	db.SetConnMaxLifetime(0)

	ctx, cancel := context.WithTimeout(context.Background(), poolPingTimeout)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

// buildDSN 生成 modernc.org/sqlite 的 file: URI DSN。
// 写连接（write=true）每连接 PRAGMA：busy_timeout=5000、journal_mode=WAL、synchronous=NORMAL、
// wal_autocheckpoint=2000、journal_size_limit=64MiB、foreign_keys(主库 1 / 评论库 0)、
// cache_size(主库 -8000 / 评论库 -4000)、temp_store=1、mmap_size=32MiB + `_txlock=immediate`。
// 读连接（write=false）只设读路径相关项：busy_timeout、foreign_keys、cache_size、
// temp_store、mmap_size 与 query_only(1)；不再重复下发 journal_mode/synchronous 等写语义 PRAGMA
// （journal_mode=WAL 是库级持久属性，由写连接建立时设置）。
func buildDSN(path string, foreignKeys, write bool) string {
	q := url.Values{}
	add := func(pragma string) { q.Add("_pragma", pragma) }
	add("busy_timeout(5000)")
	if write {
		add("journal_mode(WAL)")
		add("synchronous(NORMAL)")
	} else {
		// 只读连接池兜底：任何误写都会立刻报错，而不是静默写入。
		add("query_only(1)")
	}
	if foreignKeys {
		add("foreign_keys(1)")
		add("cache_size(-8000)")
	} else {
		add("foreign_keys(0)")
		add("cache_size(-4000)")
	}
	if write {
		add("wal_autocheckpoint(2000)")
		add("journal_size_limit(67108864)")
	}
	add("temp_store(1)")
	add("mmap_size(33554432)")
	if write {
		q.Set("_txlock", "immediate")
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: q.Encode()}
	return u.String()
}

// MainWrite 返回主库写连接池（MaxOpenConns=1）。
func (m *DBManager) MainWrite() *sql.DB { return m.mainWrite }

// MainRead 返回主库读连接池（MaxOpenConns=6）。
func (m *DBManager) MainRead() *sql.DB { return m.mainRead }

// Paths 返回规范化后的（主库, 评论库, 拆分标记）绝对路径。
func (m *DBManager) Paths() (mainPath, commentsPath, markerPath string) {
	return m.mainPath, m.commentsPath, m.markerPath
}

// Close 关闭双库全部连接池（幂等）。
func (m *DBManager) Close() error {
	var errs []error

	m.commentMu.Lock()
	if m.commentOpened {
		if m.commentRead != nil {
			errs = append(errs, m.commentRead.Close())
			m.commentRead = nil
		}
		if m.commentWrite != nil {
			errs = append(errs, m.commentWrite.Close())
			m.commentWrite = nil
		}
		m.commentOpened = false
	}
	m.commentMu.Unlock()

	if m.mainRead != nil {
		errs = append(errs, m.mainRead.Close())
	}
	if m.mainWrite != nil {
		errs = append(errs, m.mainWrite.Close())
	}
	return errors.Join(errs...)
}

// RefreshSplitState 重新按「标记文件是否存在」（os.Stat）判定分库路由并刷新缓存。
// 只探测存在性，绝不解析 comments-db-split.json 内容；不创建/删除标记文件。
func (m *DBManager) RefreshSplitState() (bool, error) {
	_, err := os.Stat(m.markerPath)
	active := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		m.setSplitActive(false)
		return false, fmt.Errorf("storage: 探测评论库拆分标记失败 %s: %w", m.markerPath, err)
	}
	m.setSplitActive(active)
	return active, nil
}

func (m *DBManager) setSplitActive(active bool) {
	m.splitMu.Lock()
	m.splitActive = active
	m.splitChecked = true
	m.splitMu.Unlock()
}

// SplitActive 返回缓存的拆分激活状态（进程启动时已探测一次，可调用 RefreshSplitState 刷新）。
func (m *DBManager) SplitActive() bool {
	m.splitMu.RLock()
	checked, active := m.splitChecked, m.splitActive
	m.splitMu.RUnlock()
	if checked {
		return active
	}
	got, _ := m.RefreshSplitState()
	return got
}

// ensureCommentPools 按需打开评论库读写连接池（foreign_keys=0）。
// 评论库文件缺失时返回明确错误，绝不隐式创建空库。
func (m *DBManager) ensureCommentPools() error {
	m.commentMu.Lock()
	defer m.commentMu.Unlock()
	if m.commentOpened {
		return nil
	}
	if _, err := os.Stat(m.commentsPath); err != nil {
		m.lastCommentErr = fmt.Errorf("storage: 评论库不可访问 %s（拆分标记存在但评论库缺失）: %w", m.commentsPath, err)
		return m.lastCommentErr
	}
	cw, err := openPool(m.commentsPath, false, true)
	if err != nil {
		m.lastCommentErr = fmt.Errorf("storage: 打开评论库写连接池失败: %w", err)
		return m.lastCommentErr
	}
	cr, err := openPool(m.commentsPath, false, false)
	if err != nil {
		_ = cw.Close()
		m.lastCommentErr = fmt.Errorf("storage: 打开评论库读连接池失败: %w", err)
		return m.lastCommentErr
	}
	m.commentWrite, m.commentRead = cw, cr
	m.commentOpened = true
	m.lastCommentErr = nil
	return nil
}

// CommentWriteDB 返回评论三表（comments/comment_users/emotes）的写连接池：
// 拆分激活（标记存在）时走 comments.sqlite；未激活时回落主库写池（兼容旧库/回滚）。
func (m *DBManager) CommentWriteDB() (*sql.DB, error) {
	if !m.SplitActive() {
		return m.mainWrite, nil
	}
	if err := m.ensureCommentPools(); err != nil {
		return nil, err
	}
	return m.commentWrite, nil
}

// CommentReadDB 返回评论三表的读连接池：拆分激活走 comments.sqlite，否则回落主库读池。
func (m *DBManager) CommentReadDB() (*sql.DB, error) {
	if !m.SplitActive() {
		return m.mainRead, nil
	}
	if err := m.ensureCommentPools(); err != nil {
		return nil, err
	}
	return m.commentRead, nil
}
