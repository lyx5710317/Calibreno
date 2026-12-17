package calibre

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// SQL identifiers come from the supported Calibre schema, never from a
// manifest. Save shared entities by value: their numeric IDs may be reused.
type trashRelation struct {
	table, columns     string
	entity, key, extra string
}

var trashRelations = []trashRelation{
	{"books_authors_link", "author", "authors", "name", "sort,link"},
	{"books_tags_link", "tag", "tags", "name", "link"},
	{"books_publishers_link", "publisher", "publishers", "name", "sort,link"},
	{"books_series_link", "series", "series", "name", "sort,link"},
	{"books_ratings_link", "rating", "ratings", "rating", "link"},
	{"books_languages_link", "lang_code,item_order", "languages", "lang_code", "link"},
	{table: "comments", columns: "text"},
	{table: "identifiers", columns: "type,val"},
	{table: "last_read_positions", columns: "format,user,device,cfi,epoch,pos_frac"},
	{table: "annotations", columns: "format,user_type,user,timestamp,annot_id,annot_type,annot_data,searchable_text"},
	{table: "books_plugin_data", columns: "name,val"},
	{table: "book_storage", columns: "format,user_type,user,timestamp,data"},
	{table: "books_pages_link", columns: "pages,algorithm,format,format_size,timestamp,needs_scan"},
	{table: "annotations_dirtied"},
}

type trashBook struct {
	Sort, AuthorSort, Added, Published sql.NullString
	SeriesIndex                        float64
	Cover                              bool
	Rows                               map[string][][]*string
	Options                            []trashOption
}
type trashOption struct {
	Format string
	Data   []byte
}

func (m *trashManifest) captureBook(tx *sql.Tx) error {
	b := &m.Record
	if err := tx.QueryRow("SELECT sort,author_sort,CAST(timestamp AS TEXT),CAST(pubdate AS TEXT),series_index,has_cover FROM books WHERE id=?", m.ID).Scan(&b.Sort, &b.AuthorSort, &b.Added, &b.Published, &b.SeriesIndex, &b.Cover); err != nil {
		return err
	}
	// Never lose custom values via a Calibre-generated delete trigger.
	ids, err := tx.Query("SELECT id, normalized FROM custom_columns")
	if err != nil {
		return err
	}
	var tables []string
	for ids.Next() {
		var id int64
		var normalized bool
		if err := ids.Scan(&id, &normalized); err != nil {
			ids.Close()
			return err
		}
		table := fmt.Sprintf("custom_column_%d", id)
		if normalized {
			table = "books_" + table + "_link"
		}
		tables = append(tables, table)
	}
	ids.Close()
	if err := ids.Err(); err != nil {
		return err
	}
	for _, table := range tables {
		var count int
		if err := tx.QueryRow("SELECT count(*) FROM "+table+" WHERE book=?", m.ID).Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return ErrTrashCustom
		}
	}
	b.Rows = make(map[string][][]*string)
	for _, r := range trashRelations {
		exists, err := hasTable(tx, r.table)
		if err != nil {
			return err
		}
		if !exists {
			continue
		}
		if err := b.captureRelation(tx, r, m.ID); err != nil {
			return err
		}
	}
	rows, err := tx.Query("SELECT format,data FROM conversion_options WHERE book=?", m.ID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var v trashOption
		if err := rows.Scan(&v.Format, &v.Data); err != nil {
			return err
		}
		b.Options = append(b.Options, v)
	}
	return rows.Err()
}

func (b *trashBook) captureRelation(tx *sql.Tx, r trashRelation, id int64) error {
	cols := r.columns
	from := r.table + " AS l"
	if r.entity != "" {
		field, rest, _ := strings.Cut(cols, ",")
		cols = "e." + r.key + ",e." + strings.ReplaceAll(r.extra, ",", ",e.")
		if rest != "" {
			cols += ",l." + rest
		}
		from += " LEFT JOIN " + r.entity + " AS e ON e.id=l." + field
	} else if cols == "" {
		cols = "1"
	} else {
		cols = strings.ReplaceAll(cols, ",timestamp", ",CAST(timestamp AS TEXT)")
	}
	order := "l.id"
	if r.table == "books_pages_link" {
		order = "l.book"
	}
	rows, err := tx.Query("SELECT "+cols+" FROM "+from+" WHERE l.book=? ORDER BY "+order, id)
	if err != nil {
		return err
	}
	defer rows.Close()
	fields, err := rows.Columns()
	if err != nil {
		return err
	}
	for rows.Next() {
		v := make([]*string, len(fields))
		args := make([]any, len(v))
		for i := range v {
			args[i] = &v[i]
		}
		if err := rows.Scan(args...); err != nil {
			return err
		}
		if r.entity != "" && v[0] == nil {
			return ErrBookChanged
		}
		b.Rows[r.table] = append(b.Rows[r.table], v)
	}
	return rows.Err()
}

func (b *trashBook) restoreRelations(tx *sql.Tx, id int64) error {
	for _, r := range trashRelations {
		for _, v := range b.Rows[r.table] {
			args := []any{id}
			columns := "book"
			if r.columns != "" {
				columns += "," + r.columns
			}
			if r.entity != "" {
				extra := strings.Split(r.extra, ",")
				if len(v) < 1+len(extra) || v[0] == nil {
					return ErrTrashInvalid
				}
				values := map[string]any{}
				for i, k := range extra {
					values[k] = v[i+1]
				}
				target, err := itemID(tx, r.entity, r.key, *v[0], values)
				if err != nil {
					return err
				}
				args = append(args, target)
				v = v[1+len(extra):]
			}
			if r.table == "books_pages_link" {
				if _, err := tx.Exec("DELETE FROM books_pages_link WHERE book=?", id); err != nil {
					return err
				}
			}
			if r.columns != "" {
				for _, x := range v {
					args = append(args, x)
				}
			}
			if len(args) != 1+strings.Count(columns, ",") {
				return ErrTrashInvalid
			}
			if _, err := tx.Exec("INSERT INTO "+r.table+"("+columns+") VALUES(?"+strings.Repeat(",?", len(args)-1)+")", args...); err != nil {
				return err
			}
		}
	}
	for _, v := range b.Options {
		if _, err := tx.Exec("INSERT INTO conversion_options(book,format,data) VALUES(?,?,?)", id, v.Format, v.Data); err != nil {
			return err
		}
	}
	return nil
}

func (m *trashManifest) restoreRecord(tx *sql.Tx) (int64, string, error) {
	var id int64
	var dir string
	err := tx.QueryRow("SELECT id,path FROM books WHERE uuid=?", m.UUID).Scan(&id, &dir)
	if m.Format == "" {
		if err == nil {
			return 0, "", ErrTrashConflict
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return 0, "", err
		}
		b := m.Record
		var taken bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM books WHERE id=?)", m.ID).Scan(&taken); err != nil {
			return 0, "", err
		}
		var original any = m.ID
		if taken {
			original = nil
		}
		res, err := tx.Exec("INSERT INTO books(id,title,author_sort,timestamp,pubdate,series_index,has_cover,last_modified) VALUES(?,?,?,?,?,?,?,?)", original, m.Title, b.AuthorSort, b.Added, b.Published, b.SeriesIndex, b.Cover, formatTime(time.Now()))
		if err != nil {
			return 0, "", err
		}
		id, err = res.LastInsertId()
		if err != nil {
			return 0, "", err
		}
		dir = m.Dir
		if taken {
			dir = strings.TrimSuffix(dir, fmt.Sprintf(" (%d)", m.ID)) + fmt.Sprintf(" (%d)", id)
		}
		if _, err := tx.Exec("UPDATE books SET path=?,uuid=?,sort=? WHERE id=?", dir, m.UUID, b.Sort, id); err != nil {
			return 0, "", err
		}
		if err := b.restoreRelations(tx, id); err != nil {
			return 0, "", err
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		return 0, "", ErrTrashMissingBook
	} else if err != nil {
		return 0, "", err
	}
	for _, f := range m.Formats {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM data WHERE book=? AND format=?)", id, f.Format).Scan(&exists); err != nil {
			return 0, "", err
		}
		if exists {
			return 0, "", ErrTrashConflict
		}
		if _, err := tx.Exec("INSERT INTO data(book,format,name,uncompressed_size) VALUES(?,?,?,?)", id, f.Format, f.Name, f.Size); err != nil {
			return 0, "", err
		}
	}
	if err := touchTrashBook(tx, id); err != nil {
		return 0, "", err
	}
	return id, dir, nil
}

func touchTrashBook(tx *sql.Tx, id int64) error {
	if _, err := tx.Exec("UPDATE books SET last_modified=? WHERE id=?", formatTime(time.Now()), id); err != nil {
		return err
	}
	_, err := tx.Exec("INSERT OR IGNORE INTO metadata_dirtied(book) VALUES(?)", id)
	return err
}
