package api

import (
	"strconv"

	"github.com/wangzexi/atrace/server/v2/store"
)

// dependentsBody is the answer when taking an entry away would leave public entries pointing at nothing.
// The caller asks again with confirm=true to go ahead.
func dependentsBody(e *store.DependentsError) map[string]any {
	return map[string]any{
		"error":   "public_dependents",
		"count":   e.Count,
		"message": "有 " + strconv.Itoa(e.Count) + " 条已公开的内容（评论、转发、引用、点赞或收藏）指向它。继续的话，它们会变成没头没尾的话。仍要继续吗？",
	}
}
