package calibre

import (
	"context"
	"strings"
)

// MetadataPresence is all the batch filters need. Large descriptions and
// format paths stay in SQLite until a book's details are actually opened.
type MetadataPresence struct {
	UUID              string
	ISBN, Description bool
}

// MetadataPresenceByID reads only the requested books. Chunking keeps the
// query below SQLite's parameter limit and yields the single connection.
func (l *Library) MetadataPresenceByID(ctx context.Context, ids []int64) (map[int64]MetadataPresence, error) {
	out := make(map[int64]MetadataPresence, len(ids))
	for len(ids) > 0 {
		n := min(len(ids), 400)
		args := make([]any, n)
		for i, id := range ids[:n] {
			args[i] = id
		}
		ids = ids[n:]
		rows, err := l.db.QueryContext(ctx, `SELECT b.id, IFNULL(b.uuid,''),
			IFNULL(i.val,'') <> '', IFNULL(c.text,'') <> ''
			FROM books b
			LEFT JOIN identifiers i ON i.book=b.id AND i.type='isbn'
			LEFT JOIN comments c ON c.book=b.id
			WHERE b.id IN (?`+strings.Repeat(",?", n-1)+")", args...)
		if err != nil {
			return nil, err
		}
		for rows.Next() {
			var id int64
			var p MetadataPresence
			if err := rows.Scan(&id, &p.UUID, &p.ISBN, &p.Description); err != nil {
				rows.Close()
				return nil, err
			}
			out[id] = p
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
