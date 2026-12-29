package testfixture

import (
	"database/sql"
	"os"
	"path/filepath"
	"testing"
)

func TestSyntheticFixturesMatchContractScale(t *testing.T) {
	dir := t.TempDir()
	mainPath := filepath.Join(dir, MainSampleName)
	commentsPath := filepath.Join(dir, CommentsSampleName)
	if err := materializeFixture(MainSampleName, mainPath); err != nil {
		t.Fatalf("生成主库夹具失败: %v", err)
	}
	if err := materializeFixture(CommentsSampleName, commentsPath); err != nil {
		t.Fatalf("生成评论库夹具失败: %v", err)
	}

	main := openFixtureDB(t, mainPath)
	defer main.Close()
	counts := map[string]int{
		"videos":         syntheticVideoCount,
		"video_parts":    syntheticVideoPartCount,
		"favorite_lists": syntheticFavoriteListCount,
		"subscriptions":  syntheticSubscriptionCount,
		"covers":         syntheticCoverCount,
		"upper":          syntheticUpperCount,
		"danmaku_files":  syntheticDanmakuFileCount,
		"download_queue": syntheticDownloadQueueRows,
		"settings":       syntheticSettingCount,
		"migrations":     syntheticMigrationCount,
	}
	for table, want := range counts {
		if got := queryCount(t, main, table); got != want {
			t.Errorf("%s 行数 = %d, want %d", table, got, want)
		}
	}
	if got := queryCount(t, main, "coverables"); got != syntheticCoverableCount {
		t.Errorf("coverables 行数 = %d, want %d", got, syntheticCoverableCount)
	}
	if got := queryCount(t, main, "favorite_list_videos"); got != syntheticFavoriteLinks {
		t.Errorf("favorite_list_videos 行数 = %d, want %d", got, syntheticFavoriteLinks)
	}
	if got := queryCount(t, main, "subscription_videos"); got != syntheticSubscriptionLinks {
		t.Errorf("subscription_videos 行数 = %d, want %d", got, syntheticSubscriptionLinks)
	}
	for _, legacy := range []string{"comments", "comment_users", "emotes", "danmaku"} {
		if got := queryCount(t, main, legacy); got != 0 {
			t.Errorf("主库遗留表 %s 应为空, got %d", legacy, got)
		}
	}
	var total int64
	if err := main.QueryRow(`SELECT COALESCE(SUM(count), 0) FROM danmaku_files`).Scan(&total); err != nil {
		t.Fatal(err)
	}
	if total != syntheticDanmakuTotal {
		t.Errorf("danmaku_files count 合计 = %d, want %d", total, syntheticDanmakuTotal)
	}

	comments := openFixtureDB(t, commentsPath)
	defer comments.Close()
	for table, want := range map[string]int{
		"comments":      syntheticCommentCount,
		"comment_users": syntheticCommentUserCount,
		"emotes":        syntheticEmoteCount,
	} {
		if got := queryCount(t, comments, table); got != want {
			t.Errorf("comments.sqlite %s 行数 = %d, want %d", table, got, want)
		}
	}
	var roots int
	if err := comments.QueryRow(`SELECT COUNT(*) FROM comments WHERE video_id = ? AND root = 0`, vDemo).Scan(&roots); err != nil {
		t.Fatal(err)
	}
	if roots != 69 {
		t.Errorf("vDemo 主评论数 = %d, want 69", roots)
	}
}

func TestMaterializeFallsBackWhenSampleMissing(t *testing.T) {
	dir := t.TempDir()
	missingSrc := filepath.Join(dir, "testdata", MainSampleName)
	dst := filepath.Join(dir, "generated", MainSampleName)
	Materialize(t, missingSrc, dst)

	db := openFixtureDB(t, dst)
	defer db.Close()
	if got := queryCount(t, db, "videos"); got != syntheticVideoCount {
		t.Fatalf("缺失样本回落生成的 videos = %d, want %d", got, syntheticVideoCount)
	}

	// 样本存在时走直接复制分支（内容逐字节一致）。
	existingSrc := filepath.Join(dir, "existing", MainSampleName)
	copyDst := filepath.Join(dir, "copied", MainSampleName)
	if err := copyFile(dst, existingSrc); err != nil {
		t.Fatal(err)
	}
	Materialize(t, existingSrc, copyDst)
	srcInfo, err := os.Stat(existingSrc)
	if err != nil {
		t.Fatal(err)
	}
	copyInfo, err := os.Stat(copyDst)
	if err != nil {
		t.Fatal(err)
	}
	if srcInfo.Size() == 0 || srcInfo.Size() != copyInfo.Size() {
		t.Fatalf("复制分支大小不一致: src=%d copy=%d", srcInfo.Size(), copyInfo.Size())
	}
}

func openFixtureDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.ToSlash(path))
	if err != nil {
		t.Fatalf("打开夹具库失败: %v", err)
	}
	return db
}

func queryCount(t *testing.T, db *sql.DB, table string) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM ` + table).Scan(&n); err != nil {
		t.Fatalf("统计 %s 失败: %v", table, err)
	}
	return n
}
