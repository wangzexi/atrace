package core

import (
	"context"
	"regexp"
)

var xiaohongshuPlatformCommentID = regexp.MustCompile(`^[0-9a-f]{24}$`)

// XiaohongshuCommentIDs keeps existing object IDs when a historical observation
// identifies the platform comment. If a legacy object collapsed several source
// comments, its first identifiable observation keeps that object ID.
func (s *Store) XiaohongshuCommentIDs(ctx context.Context, note string) (map[string]string, error) {
	rows, err := s.reads.QueryContext(ctx, `WITH RECURSIVE thread(id) AS (
		SELECT object_id FROM object_version WHERE in_reply_to=?
		UNION
		SELECT v.object_id FROM object_version v JOIN thread t ON v.in_reply_to=t.id
	)
	SELECT v.object_id, json_extract(o.raw, '$.response.id')
	FROM thread t JOIN object_version v ON v.object_id=t.id JOIN observation o ON o.version_id=v.id
	WHERE v.object_id GLOB 'xiaohongshu:comment:*'
		AND json_extract(o.raw, '$.source')='xiaohongshu.page.comments'
		AND json_extract(o.raw, '$.note')=?
		AND json_type(o.raw, '$.response.id')='text'
	ORDER BY v.id`, "xiaohongshu:note:"+note, note)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := make(map[string]string)
	usedObjects := make(map[string]bool)
	for rows.Next() {
		var object, platformID string
		if err := rows.Scan(&object, &platformID); err != nil {
			return nil, err
		}
		if !xiaohongshuPlatformCommentID.MatchString(platformID) || usedObjects[object] {
			continue
		}
		usedObjects[object] = true
		if ids[platformID] == "" {
			ids[platformID] = object
		}
	}
	return ids, rows.Err()
}
