package storage

// 多态封面 coverable_type 的完整类名（与旧版 Laravel get_class($model) 一致）。
const (
	CoverableTypeVideo        = "App\\Models\\Video"
	CoverableTypeFavoriteList = "App\\Models\\FavoriteList"
	CoverableTypeSubscription = "App\\Models\\Subscription"
	CoverableTypeUpper        = "App\\Models\\Upper"
)

// isDigits 判断字符串是否全部由十进制数字组成（空串返回 false）。
func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}
