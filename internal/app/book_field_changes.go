package app

import "dalibre/internal/calibre"

// A bookFieldChanges tracks optimistic edits to one field until the library has
// read a snapshot that includes the saved value.
type bookFieldChanges[T comparable] map[int64]*bookFieldChange[T]

type bookFieldChange[T comparable] struct {
	book        *calibre.Book
	wanted      T
	saved       T
	writing     bool
	needsReload bool
	openEditor  bool
}

func (changes bookFieldChanges[T]) forBook(book *calibre.Book) *bookFieldChange[T] {
	if change := changes[book.ID]; change != nil && change.book.UUID == book.UUID {
		return change
	}
	return nil
}

func (changes bookFieldChanges[T]) value(book *calibre.Book, fromSnapshot T) T {
	if change := changes.forBook(book); change != nil {
		return change.wanted
	}
	return fromSnapshot
}

func (changes bookFieldChanges[T]) hasWrites() bool {
	for _, change := range changes {
		if change.writing {
			return true
		}
	}
	return false
}

// afterSnapshot captures the edits a new read can replace. Newer edits to the
// same book keep their preview even if that read finishes later.
func (changes bookFieldChanges[T]) afterSnapshot() func() {
	var settled []*bookFieldChange[T]
	for _, change := range changes {
		if !change.writing {
			settled = append(settled, change)
		}
	}
	return func() {
		for _, change := range settled {
			if id := change.book.ID; changes[id] == change {
				delete(changes, id)
			}
		}
	}
}

func setBookField[T comparable](a *App, changes *bookFieldChanges[T], book *calibre.Book, value T, snapshot func(*calibre.Book) T, write func(*calibre.Library, *calibre.Book, T) error) {
	lib := a.lib
	current := a.byID[book.ID]
	if lib == nil || a.loading || current == nil || current.UUID != book.UUID {
		return
	}
	saved := snapshot(current)
	if value == changes.value(current, saved) {
		return
	}
	previous := changes.forBook(current)
	if previous != nil && previous.writing {
		previous.wanted = value
		return
	}
	change := &bookFieldChange[T]{book: current, wanted: value, saved: saved}
	if previous != nil {
		// The library snapshot may still be catching up with the last write.
		change.saved = previous.saved
		change.needsReload = previous.needsReload
	}
	if *changes == nil {
		*changes = make(bookFieldChanges[T])
	}
	(*changes)[book.ID] = change
	saveBookField(a, changes, lib, change, write)
}

func saveBookField[T comparable](a *App, changes *bookFieldChanges[T], lib *calibre.Library, change *bookFieldChange[T], write func(*calibre.Library, *calibre.Book, T) error) {
	book, value := change.book, change.wanted
	change.writing = true
	a.run(func() {
		err := write(lib, book, value)
		a.post(func() {
			if a.lib != lib || (*changes)[book.ID] != change {
				return
			}
			change.writing = false
			if err == nil {
				change.saved = value
				change.needsReload = true
			} else if change.wanted == value {
				change.wanted = change.saved
				a.toastError(err)
			}
			if change.wanted != change.saved {
				saveBookField(a, changes, lib, change, write)
				return
			}
			if change.needsReload {
				a.reload(nil)
			} else {
				delete(*changes, book.ID)
			}
			if change.openEditor && !a.loading && !a.editOpen {
				a.openEditor(book)
			}
			a.startLibraryOpen()
		})
	})
}
