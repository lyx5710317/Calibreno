package calibre

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	"image/jpeg"
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Metadata is what the user edits about a book.
type Metadata struct {
	Title       string
	Authors     []string
	AuthorSort  string // computed from Authors when empty
	Series      string
	SeriesIndex float64
	Tags        []string
	Publisher   string
	Rating      int // 0–10
	Pubdate     time.Time
	Languages   []string // ISO 639-2, as "eng"
	Identifiers map[string]string
	Comments    string
}

// Metadata returns the editable metadata of a loaded book.
func (b *Book) Metadata(d *Details) Metadata {
	m := Metadata{
		Title: b.Title, Authors: append([]string(nil), b.Authors...), AuthorSort: b.AuthorSort,
		Series: b.Series, SeriesIndex: b.SeriesIndex, Tags: append([]string(nil), b.Tags...),
		Publisher: b.Publisher, Rating: b.Rating, Pubdate: b.Pubdate,
		Languages: append([]string(nil), b.Languages...), Identifiers: map[string]string{},
	}
	if d != nil {
		m.Comments = d.Comments
		for k, v := range d.Identifiers {
			m.Identifiers[k] = v
		}
	}
	return m
}

func (m *Metadata) normalize() {
	m.Title = strings.TrimSpace(m.Title)
	if m.Title == "" {
		m.Title = "Unknown"
	}
	m.Authors = cleanList(m.Authors)
	if len(m.Authors) == 0 {
		m.Authors = []string{"Unknown"}
	}
	if strings.TrimSpace(m.AuthorSort) == "" {
		m.AuthorSort = AuthorsSort(m.Authors)
	}
	m.Tags = cleanList(m.Tags)
	m.Languages = cleanList(m.Languages)
	m.Series = strings.TrimSpace(m.Series)
	m.Publisher = strings.TrimSpace(m.Publisher)
	if m.SeriesIndex <= 0 {
		m.SeriesIndex = 1
	}
	m.Rating = max(0, min(10, m.Rating))
}

func cleanList(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" || seen[strings.ToLower(s)] {
			continue
		}
		seen[strings.ToLower(s)] = true
		out = append(out, s)
	}
	return out
}

// PreviewMetadata resolves the values a metadata write would show in the
// library, including the spelling of existing authors, tags and other names.
func (l *Library) PreviewMetadata(m Metadata) (Metadata, error) {
	return l.previewMetadata(m, false)
}

// PreviewRecoveryMetadata retains an explicit Calibre series position, including zero.
func (l *Library) PreviewRecoveryMetadata(m Metadata) (Metadata, error) {
	return l.previewMetadata(m, true)
}

func (l *Library) previewMetadata(m Metadata, preserveSeriesIndex bool) (Metadata, error) {
	seriesIndex := m.SeriesIndex
	m.normalize()
	if preserveSeriesIndex {
		m.SeriesIndex = seriesIndex
	}
	lookup := func(table, column, value string) (string, error) {
		if value == "" {
			return "", nil
		}
		var stored string
		err := l.db.QueryRow(`SELECT `+column+` FROM `+table+` WHERE `+column+` = ?`, value).Scan(&stored)
		if errors.Is(err, sql.ErrNoRows) {
			return value, nil
		}
		return stored, err
	}
	for i, name := range m.Authors {
		stored, err := lookup("authors", "name", storedAuthor(name))
		if err != nil {
			return Metadata{}, err
		}
		m.Authors[i] = AuthorName(stored)
	}
	for _, names := range []struct {
		table, column string
		values        []string
	}{
		{"tags", "name", m.Tags},
		{"languages", "lang_code", m.Languages},
	} {
		for i, value := range names.values {
			stored, err := lookup(names.table, names.column, value)
			if err != nil {
				return Metadata{}, err
			}
			names.values[i] = stored
		}
	}
	var err error
	if m.Series, err = lookup("series", "name", m.Series); err != nil {
		return Metadata{}, err
	}
	if m.Publisher, err = lookup("publishers", "name", m.Publisher); err != nil {
		return Metadata{}, err
	}
	m.Pubdate = parseTime(formatTime(m.Pubdate))
	identifiers := make(map[string]string, len(m.Identifiers))
	for kind, value := range m.Identifiers {
		kind, value = cleanIdentifier(kind, value)
		if kind == "" || value == "" {
			continue
		}
		if _, exists := identifiers[kind]; exists {
			return Metadata{}, fmt.Errorf("duplicate identifier %q", kind)
		}
		identifiers[kind] = value
	}
	m.Identifiers = identifiers
	return m, nil
}

func cleanIdentifier(kind, value string) (string, string) {
	return strings.ToLower(strings.TrimSpace(kind)), strings.TrimSpace(value)
}

// itemID returns the id of the row of table whose column equals value
// (case-insensitively, as calibre's columns collate), creating it.
func itemID(tx *sql.Tx, table, column, value string, extra map[string]any) (int64, error) {
	var id int64
	err := tx.QueryRow(`SELECT id FROM `+table+` WHERE `+column+` = ?`, value).Scan(&id)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, err
	}
	cols, marks, args := []string{column}, []string{"?"}, []any{value}
	for k, v := range extra {
		cols, marks, args = append(cols, k), append(marks, "?"), append(args, v)
	}
	res, err := tx.Exec(`INSERT INTO `+table+`(`+strings.Join(cols, ",")+`) VALUES(`+strings.Join(marks, ",")+`)`, args...)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func setMetadata(tx *sql.Tx, id int64, m *Metadata, now time.Time) error {
	if _, err := tx.Exec(`UPDATE books SET title = ?, author_sort = ?, series_index = ?, pubdate = ?, last_modified = ? WHERE id = ?`,
		m.Title, m.AuthorSort, m.SeriesIndex, formatTime(m.Pubdate), formatTime(now), id); err != nil {
		return err
	}
	type link struct {
		table, linkCol, itemTable, itemCol string
		values                             []string
		extra                              func(v string) map[string]any
		stored                             func(v string) string // the name as kept, when not v
	}
	one := func(s string) []string {
		if s == "" {
			return nil
		}
		return []string{s}
	}
	links := []link{
		{"books_authors_link", "author", "authors", "name", m.Authors, func(v string) map[string]any { return map[string]any{"sort": AuthorSort(v)} }, storedAuthor},
		{"books_tags_link", "tag", "tags", "name", m.Tags, nil, nil},
		{"books_series_link", "series", "series", "name", one(m.Series), nil, nil},
		{"books_publishers_link", "publisher", "publishers", "name", one(m.Publisher), nil, nil},
	}
	for _, ln := range links {
		if _, err := tx.Exec(`DELETE FROM `+ln.table+` WHERE book = ?`, id); err != nil {
			return err
		}
		for _, v := range ln.values {
			var extra map[string]any
			if ln.extra != nil {
				extra = ln.extra(v)
			}
			if ln.stored != nil {
				v = ln.stored(v)
			}
			item, err := itemID(tx, ln.itemTable, ln.itemCol, v, extra)
			if err != nil {
				return err
			}
			if _, err := tx.Exec(`INSERT OR IGNORE INTO `+ln.table+`(book, `+ln.linkCol+`) VALUES(?, ?)`, id, item); err != nil {
				return err
			}
		}
	}
	// Languages keep their order.
	if _, err := tx.Exec(`DELETE FROM books_languages_link WHERE book = ?`, id); err != nil {
		return err
	}
	for i, code := range m.Languages {
		item, err := itemID(tx, "languages", "lang_code", code, nil)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT OR IGNORE INTO books_languages_link(book, lang_code, item_order) VALUES(?, ?, ?)`, id, item, i); err != nil {
			return err
		}
	}
	if err := setRating(tx, id, m.Rating); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM identifiers WHERE book = ?`, id); err != nil {
		return err
	}
	for typ, val := range m.Identifiers {
		typ, val = cleanIdentifier(typ, val)
		if typ == "" || val == "" {
			continue
		}
		if _, err := tx.Exec(`INSERT INTO identifiers(book, type, val) VALUES(?, ?, ?)`, id, typ, val); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM comments WHERE book = ?`, id); err != nil {
		return err
	}
	if strings.TrimSpace(m.Comments) != "" {
		if _, err := tx.Exec(`INSERT INTO comments(book, text) VALUES(?, ?)`, id, m.Comments); err != nil {
			return err
		}
	}
	// calibre rewrites metadata.opf for dirtied books the next time it runs.
	_, err := tx.Exec(`INSERT OR IGNORE INTO metadata_dirtied(book) VALUES(?)`, id)
	return err
}

// setRating keeps a link only for a rating above zero, as calibre stores it.
func setRating(tx *sql.Tx, id int64, rating int) error {
	if _, err := tx.Exec(`DELETE FROM books_ratings_link WHERE book = ?`, id); err != nil || rating <= 0 {
		return err
	}
	var ratingID int64
	err := tx.QueryRow(`SELECT id FROM ratings WHERE rating = ?`, rating).Scan(&ratingID)
	if errors.Is(err, sql.ErrNoRows) {
		result, insertErr := tx.Exec(`INSERT INTO ratings(rating) VALUES(?)`, rating)
		if insertErr != nil {
			return insertErr
		}
		ratingID, err = result.LastInsertId()
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO books_ratings_link(book, rating) VALUES(?, ?)`, id, ratingID)
	return err
}

// SetRating saves a calibre rating (0–10) for the same book identity.
// A zero rating clears the link. Other metadata and file names are preserved.
func (l *Library) SetRating(book *Book, rating int) error {
	if book == nil || book.ID <= 0 || book.UUID == "" {
		return ErrBookChanged
	}
	if rating < 0 || rating > 10 {
		return errors.New("rating must be between 0 and 10")
	}
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE books SET last_modified = ? WHERE id = ? AND uuid = ?`, formatTime(time.Now()), book.ID, book.UUID)
	if err != nil {
		return err
	}
	matched, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if matched != 1 {
		return ErrBookChanged
	}
	if err := setRating(tx, book.ID, rating); err != nil {
		return err
	}
	// Calibre can refresh its backup without losing OPF fields we don't read.
	if _, err := tx.Exec(`INSERT OR IGNORE INTO metadata_dirtied(book) VALUES(?)`, book.ID); err != nil {
		return err
	}
	return tx.Commit()
}

// removeUnused deletes authors, tags, series and publishers no book uses,
// as calibre does after edits and removals.
func removeUnused(tx *sql.Tx) error {
	for _, q := range []string{
		`DELETE FROM authors WHERE id NOT IN (SELECT author FROM books_authors_link)`,
		`DELETE FROM tags WHERE id NOT IN (SELECT tag FROM books_tags_link)`,
		`DELETE FROM series WHERE id NOT IN (SELECT series FROM books_series_link)`,
		`DELETE FROM publishers WHERE id NOT IN (SELECT publisher FROM books_publishers_link)`,
	} {
		if _, err := tx.Exec(q); err != nil {
			return err
		}
	}
	return nil
}

// UpdateMetadata saves m for the book and, when its title or first author
// changed, moves its folder and files to the names calibre would give them.
func (l *Library) UpdateMetadata(id int64, m Metadata) error {
	old, err := l.Book(id)
	if err != nil {
		return err
	}
	return l.updateMetadata(old, m, false, nil, "")
}

// UpdateMetadataChecked refuses edits based on a stale preview.
func (l *Library) UpdateMetadataChecked(old *Book, m Metadata) error {
	return l.updateMetadata(old, m, true, nil, "")
}

// UpdateMetadataWithUndo records the resulting version inside the write
// transaction. A later edit must not become the starting point for Undo.
func (l *Library) UpdateMetadataWithUndo(old *Book, before, after Metadata) (func() error, error) {
	var written Book
	if err := l.updateMetadataWithSort(old, after, true, nil, "", nil, false, &written); err != nil {
		return nil, err
	}
	sort := old.Sort
	return func() error {
		return l.UpdateRecoveryMetadataChecked(&written, before, &sort)
	}, nil
}

// UpdateRecoveryMetadataChecked restores a stored title sort together with
// its title, while retaining the normal checked metadata and layout write.
func (l *Library) UpdateRecoveryMetadataChecked(old *Book, m Metadata, titleSort *string) error {
	return l.updateMetadataWithSort(old, m, true, nil, "", titleSort, true, nil)
}

func (l *Library) updateMetadata(old *Book, m Metadata, check bool, types *bookTypeWrite, status BookStatus) error {
	return l.updateMetadataWithSort(old, m, check, types, status, nil, false, nil)
}

func (l *Library) updateMetadataWithSort(old *Book, m Metadata, check bool, types *bookTypeWrite, status BookStatus, titleSort *string, preserveSeriesIndex bool, written *Book) error {
	if old == nil || old.ID <= 0 {
		return ErrBookChanged
	}
	seriesIndex := m.SeriesIndex
	m.normalize()
	if preserveSeriesIndex {
		m.SeriesIndex = seriesIndex
	}
	id := old.ID
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	oldPath := old.Path
	if check {
		if err := checkBookVersion(tx, old); err != nil {
			return err
		}
	} else {
		// Another unchecked edit may have renamed the folder after Book loaded
		// it. Move from the current folder using the same write lock.
		err := tx.QueryRow(`SELECT path FROM books WHERE id = ? AND IFNULL(uuid, '') = ?`, id, old.UUID).Scan(&oldPath)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrBookChanged
		}
		if err != nil {
			return err
		}
	}
	if types != nil {
		if err := types.apply(tx, old); err != nil {
			return err
		}
	}
	if status != "" {
		if err := setBookStatus(tx, old, status); err != nil {
			return err
		}
	}
	now := time.Now()
	if err := setMetadata(tx, id, &m, now); err != nil {
		return err
	}
	if titleSort != nil {
		if _, err := tx.Exec("UPDATE books SET sort = ? WHERE id = ?", *titleSort, id); err != nil {
			return err
		}
	}
	if err := removeUnused(tx); err != nil {
		return err
	}
	undo, oldParent, err := l.relocate(tx, id, oldPath, m.Title, m.Authors[0])
	if err != nil {
		return err
	}
	if written != nil {
		if err := readBookVersion(tx, id, written); err != nil {
			undo()
			return err
		}
	}
	if err := tx.Commit(); err != nil {
		undo()
		return err
	}
	if oldParent != "" {
		removeIfEmpty(oldParent, l.Root)
	}
	l.writeOPFBestEffort(id)
	return nil
}

// relocate moves the book's folder and files to the names for title and
// author, inside tx. Keep the old parent available for rollback until commit.
func (l *Library) relocate(tx *sql.Tx, id int64, oldPath, title, author string) (undo func(), oldParent string, err error) {
	undo = func() {}
	keep := l.keepNames.Load()
	newPath := BookPath(id, title, author, keep)
	type file struct{ format, name string }
	var files []file
	rows, err := tx.Query(`SELECT format, name FROM data WHERE book = ?`, id)
	if err != nil {
		return undo, "", err
	}
	for rows.Next() {
		var f file
		if err := rows.Scan(&f.format, &f.name); err != nil {
			rows.Close()
			return undo, "", err
		}
		files = append(files, f)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return undo, "", err
	}
	newName := BookFileName(title, author, keep)
	if newPath == oldPath {
		same := true
		for _, f := range files {
			same = same && f.name == newName
		}
		if same {
			return undo, "", nil
		}
	}

	oldDir := filepath.Join(l.Root, filepath.FromSlash(oldPath))
	newDir := filepath.Join(l.Root, filepath.FromSlash(newPath))
	var moves [][2]string // done moves, to undo in reverse
	undo = func() {
		for i := len(moves) - 1; i >= 0; i-- {
			os.Rename(moves[i][1], moves[i][0])
		}
	}
	if newPath != oldPath && oldPath != "" {
		if _, err := os.Stat(oldDir); err == nil {
			if err := os.MkdirAll(filepath.Dir(newDir), 0o755); err != nil {
				return undo, "", err
			}
			if err := os.Rename(oldDir, newDir); err != nil {
				return undo, "", fmt.Errorf("move book folder: %w", err)
			}
			moves = append(moves, [2]string{oldDir, newDir})
			oldParent = filepath.Dir(oldDir)
		}
	}
	if err := os.MkdirAll(newDir, 0o755); err != nil {
		undo()
		return func() {}, "", err
	}
	for _, f := range files {
		ext := "." + strings.ToLower(f.format)
		from, to := filepath.Join(newDir, f.name+ext), filepath.Join(newDir, newName+ext)
		if from != to {
			if _, err := os.Stat(from); err == nil {
				if err := os.Rename(from, to); err != nil {
					undo()
					return func() {}, "", err
				}
				moves = append(moves, [2]string{from, to})
			}
		}
	}
	if _, err := tx.Exec(`UPDATE books SET path = ? WHERE id = ?`, newPath, id); err != nil {
		undo()
		return func() {}, "", err
	}
	if _, err := tx.Exec(`UPDATE data SET name = ? WHERE book = ?`, newName, id); err != nil {
		undo()
		return func() {}, "", err
	}
	return undo, oldParent, nil
}

func removeIfEmpty(dir, root string) {
	if filepath.Clean(dir) == filepath.Clean(root) {
		return
	}
	if entries, err := os.ReadDir(dir); err == nil && len(entries) == 0 {
		os.Remove(dir)
	}
}

// NewBook describes a book to add.
type NewBook struct {
	Metadata Metadata
	File     string // the e-book to copy into the library
	Cover    []byte // an image in any format image.Decode reads, or nil
	UUID     string // optional identity reserved for a recoverable import
}

// AddBook copies the file into the library as a new book.
func (l *Library) AddBook(nb NewBook) (int64, error) {
	return l.addBook(nb, false)
}

// AddRestoredBook requires the reserved UUID and supplied cover to survive
// the import. Do not silently accept a partial restore.
func (l *Library) AddRestoredBook(nb NewBook) (int64, error) {
	return l.addBook(nb, true)
}

func (l *Library) addBook(nb NewBook, restore bool) (int64, error) {
	m := nb.Metadata
	m.normalize()
	ext := strings.ToLower(strings.TrimPrefix(filepath.Ext(nb.File), "."))
	if ext == "" {
		return 0, fmt.Errorf("%s has no extension", nb.File)
	}
	tx, err := l.db.Begin()
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	now := time.Now()
	res, err := tx.Exec(`INSERT INTO books(title, series_index, author_sort, timestamp, pubdate, last_modified) VALUES(?, ?, ?, ?, ?, ?)`,
		m.Title, m.SeriesIndex, m.AuthorSort, formatTime(now), formatTime(m.Pubdate), formatTime(now))
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if restore {
		var exists bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM books WHERE uuid = ? AND id <> ?)", nb.UUID, id).Scan(&exists); err != nil {
			return 0, err
		}
		if exists || nb.UUID == "" {
			return 0, ErrBookChanged
		}
	}
	if nb.UUID != "" {
		if _, err := tx.Exec("UPDATE books SET uuid = ? WHERE id = ?", nb.UUID, id); err != nil {
			return 0, err
		}
	}
	if err := setMetadata(tx, id, &m, now); err != nil {
		return 0, err
	}
	keep := l.keepNames.Load()
	rel := BookPath(id, m.Title, m.Authors[0], keep)
	if restore {
		if err := l.checkImportDir(filepath.FromSlash(rel)); err != nil {
			return 0, err
		}
	}
	dir := filepath.Join(l.Root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return 0, err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return 0, err
	}
	ok := false
	defer func() {
		if !ok {
			os.RemoveAll(dir)
			removeIfEmpty(filepath.Dir(dir), l.Root)
		}
	}()
	name := BookFileName(m.Title, m.Authors[0], keep)
	size, err := copyFile(nb.File, filepath.Join(dir, name+"."+ext))
	if err != nil {
		return 0, err
	}
	hasCover := false
	if len(nb.Cover) > 0 {
		if err := writeCover(filepath.Join(dir, "cover.jpg"), nb.Cover); err == nil {
			hasCover = true
		} else if restore {
			return 0, err
		}
	}
	if _, err := tx.Exec(`UPDATE books SET path = ?, has_cover = ? WHERE id = ?`, rel, hasCover, id); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(`INSERT INTO data(book, format, uncompressed_size, name) VALUES(?, ?, ?, ?)`, id, strings.ToUpper(ext), size, name); err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	ok = true
	l.writeOPFBestEffort(id)
	return id, nil
}

// AddFormat adds or replaces one format of a book.
func (l *Library) AddFormat(id int64, file string) error {
	format := strings.ToUpper(strings.TrimPrefix(filepath.Ext(file), "."))
	if format == "" {
		return fmt.Errorf("%s has no extension", file)
	}
	// Stage potentially large inputs without holding the database write lock.
	tmp, size, err := copyToTemp(file, l.Root)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dst, name, tracked, err := l.bookFormatTarget(tx, id, format, true)
	if err != nil {
		return err
	}
	result, err := tx.Exec(`INSERT INTO data(book, format, uncompressed_size, name) VALUES(?, ?, ?, ?)
		ON CONFLICT(book, format) DO UPDATE SET uncompressed_size = excluded.uncompressed_size, name = excluded.name`,
		id, format, size, name)
	if err := checkFormatChange(result, err); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE books SET last_modified = ? WHERE id = ?`, formatTime(time.Now()), id); err != nil {
		return err
	}
	var backup string
	if tracked {
		backup, err = parkFormat(dst)
		if err != nil {
			return err
		}
	} else if _, err := os.Lstat(dst); err == nil {
		return ErrBookChanged
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err := moveStagedFormat(tmp, dst); err != nil {
		return errors.Join(err, restoreFormat(backup, dst))
	}
	if err := tx.Commit(); err != nil {
		if backup == "" {
			return errors.Join(err, os.Remove(dst))
		}
		return errors.Join(err, restoreFormat(backup, dst))
	}
	if backup != "" {
		// The format is committed. Failed cleanup only leaves a temporary copy.
		_ = os.Remove(backup)
	}
	return nil
}

func moveStagedFormat(source, target string) error {
	err := os.Rename(source, target)
	if err == nil {
		return nil
	}
	// A book folder can use a different filesystem from the library root.
	// Stage a local copy before retrying the rename there.
	local, _, copyErr := copyToTemp(source, filepath.Dir(target))
	if copyErr != nil {
		return errors.Join(err, copyErr)
	}
	defer os.Remove(local)
	return os.Rename(local, target)
}

// FormatRewritten records that a format's file was written in place, as
// the book editor saves it: its new size, and the book's modified time.
func (l *Library) FormatRewritten(id int64, format string, size int64) error {
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(`UPDATE data SET uncompressed_size = ? WHERE book = ? AND format = ?`, size, id, strings.ToUpper(format))
	if err := checkFormatChange(result, err); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE books SET last_modified = ? WHERE id = ?`, formatTime(time.Now()), id); err != nil {
		return err
	}
	return tx.Commit()
}

// RemoveFormat deletes one format of a book, file and record.
func (l *Library) RemoveFormat(id int64, format string) error {
	format = strings.ToUpper(format)
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	dst, _, _, err := l.bookFormatTarget(tx, id, format, false)
	if err != nil {
		return err
	}
	result, err := tx.Exec(`DELETE FROM data WHERE book = ? AND format = ?`, id, format)
	if err := checkFormatChange(result, err); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE books SET last_modified = ? WHERE id = ?`, formatTime(time.Now()), id); err != nil {
		return err
	}
	backup, err := parkFormat(dst)
	if err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return errors.Join(err, restoreFormat(backup, dst))
	}
	if backup != "" {
		_ = os.Remove(backup)
	}
	return nil
}

func checkFormatChange(result sql.Result, err error) error {
	if err != nil {
		return err
	}
	matched, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if matched != 1 {
		return ErrBookChanged
	}
	return nil
}

// bookFormatTarget reads the path and format name under the write lock, so
// concurrent changes to the book's metadata cannot leave a stale destination.
func (l *Library) bookFormatTarget(tx *sql.Tx, id int64, format string, add bool) (path, name string, tracked bool, err error) {
	var relative, title, author string
	var stored sql.NullString
	err = tx.QueryRow(`SELECT b.path, b.title, coalesce((
		SELECT a.name FROM books_authors_link l JOIN authors a ON a.id = l.author
		WHERE l.book = b.id ORDER BY l.id LIMIT 1
	), 'Unknown'), f.name FROM books b
	LEFT JOIN data f ON f.book = b.id AND f.format = ? WHERE b.id = ?`, format, id).
		Scan(&relative, &title, &author, &stored)
	if err != nil {
		return "", "", false, err
	}
	name = stored.String
	if !stored.Valid {
		if !add {
			return "", "", false, sql.ErrNoRows
		}
		name = BookFileName(title, AuthorName(author), l.keepNames.Load())
	}
	relative = filepath.FromSlash(relative)
	filename := name + "." + strings.ToLower(format)
	if name == "" || format == "" || !filepath.IsLocal(relative) || filepath.Clean(relative) == "." ||
		filepath.Base(filename) != filename || !filepath.IsLocal(filename) {
		return "", "", false, ErrLibraryFileOutside
	}
	dir := filepath.Join(l.Root, relative)
	if add {
		root, err := os.OpenRoot(l.Root)
		if err != nil {
			return "", "", false, err
		}
		defer root.Close()
		if err := root.MkdirAll(relative, 0o755); err != nil {
			return "", "", false, err
		}
	}
	if _, err := l.ResolveLibraryDirectory(dir); err != nil && (add || !errors.Is(err, os.ErrNotExist)) {
		return "", "", false, err
	}
	return filepath.Join(dir, filename), name, stored.Valid, nil
}

// parkFormat retains the original file until its database change is committed.
func parkFormat(path string) (string, error) {
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() && info.Mode()&os.ModeSymlink == 0 {
		return "", fmt.Errorf("format path is not a regular file: %s", path)
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".calibreno-format-*")
	if err != nil {
		return "", err
	}
	backup := tmp.Name()
	if err := tmp.Close(); err != nil {
		os.Remove(backup)
		return "", err
	}
	if err := os.Rename(path, backup); err != nil {
		os.Remove(backup)
		return "", err
	}
	return backup, nil
}

func restoreFormat(backup, path string) error {
	if backup == "" {
		return nil
	}
	return os.Rename(backup, path)
}

// SetCover replaces the book's cover with an image in any format
// image.Decode reads; it is stored as cover.jpg.
func (l *Library) SetCover(id int64, img []byte) error {
	b, err := l.Book(id)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.Dir(b), 0o755); err != nil {
		return err
	}
	if err := writeCover(l.CoverPath(b), img); err != nil {
		return err
	}
	_, err = l.db.Exec(`UPDATE books SET has_cover = 1, last_modified = ? WHERE id = ?`, formatTime(time.Now()), id)
	return err
}

// TrashDir holds removed books before they go to the system trash and
// keeps them recoverable if the system trash is unavailable.
const TrashDir = ".dalibre-trash"

// hasTable reports whether the library's database has table name.
func hasTable(db queryRower, name string) (bool, error) {
	var n int
	err := db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, name).Scan(&n)
	return n > 0, err
}

// RemoveBooks moves book folders to the library trash before committing
// their database deletion. After commit, it can hand them to the system trash.
func (l *Library) RemoveBooks(ids []int64, trash func(path string) error) (err error) {
	if len(ids) == 0 {
		return nil
	}
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	type moved struct{ from, to string }
	var dirs []moved
	stamp := time.Now().Format("20060102-150405")
	tx, err := l.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	defer func() {
		if err == nil {
			return
		}
		for i := len(dirs) - 1; i >= 0; i-- {
			d := dirs[i]
			err = errors.Join(err, root.Rename(d.to, d.from))
		}
	}()
	for _, id := range ids {
		var path string
		if err := tx.QueryRow(`SELECT path FROM books WHERE id = ?`, id).Scan(&path); err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM books WHERE id = ?`, id); err != nil {
			return err
		}
		// Tables newer calibres added, which older libraries don't have:
		// books_pages_link came with calibre 8.
		for _, table := range []string{"books_pages_link", "book_storage", "metadata_dirtied", "annotations_dirtied"} {
			if ok, err := hasTable(tx, table); err != nil {
				return err
			} else if !ok {
				continue
			}
			if _, err := tx.Exec(`DELETE FROM `+table+` WHERE book = ?`, id); err != nil {
				return err
			}
		}
		if path == "" {
			continue
		}
		from := filepath.FromSlash(path)
		if !filepath.IsLocal(from) || filepath.Clean(from) == "." || strings.EqualFold(from, TrashDir) {
			return ErrLibraryFileOutside
		}
		info, err := root.Lstat(from)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if !info.IsDir() && info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("book path is not a directory: %s", path)
		}
		if err := root.MkdirAll(TrashDir, 0o755); err != nil {
			return err
		}
		trashInfo, err := root.Lstat(TrashDir)
		if err != nil {
			return err
		}
		if !trashInfo.IsDir() {
			return fmt.Errorf("library trash is not a directory: %s", TrashDir)
		}
		to := filepath.Join(TrashDir, fmt.Sprintf("%s-%d-%s", stamp, id, newUUID()))
		if err := root.Rename(from, to); err != nil {
			return err
		}
		dirs = append(dirs, moved{from, to})
	}
	if err := removeUnused(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	for _, d := range dirs {
		if trash != nil {
			// If system trash fails, the staged folder remains recoverable.
			_ = trash(filepath.Join(l.Root, d.to))
		}
		removeIfEmpty(filepath.Dir(filepath.Join(l.Root, d.from)), l.Root)
	}
	return nil
}

func firstOr(s []string, def string) string {
	if len(s) > 0 {
		return s[0]
	}
	return def
}

func copyFile(src, dst string) (int64, error) {
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	if err == nil {
		err = out.Sync()
	}
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	return n, err
}

// writeCover stores img as a JPEG, re-encoding other formats.
func writeCover(path string, img []byte) error {
	if bytes.HasPrefix(img, []byte{0xff, 0xd8, 0xff}) {
		return os.WriteFile(path, img, 0o644)
	}
	decoded, _, err := image.Decode(bytes.NewReader(img))
	if err != nil {
		return fmt.Errorf("decode cover: %w", err)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, decoded, &jpeg.Options{Quality: 90}); err != nil {
		return err
	}
	return os.WriteFile(path, buf.Bytes(), 0o644)
}
