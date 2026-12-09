package locales

import (
	"golang.org/x/text/language"
	"golang.org/x/text/language/display"
)

var bookTypeLabels = map[string]func(Messages) string{
	"fiction":                  Messages.BookTypeFiction,
	"scienceFiction":           Messages.BookTypeScienceFiction,
	"mystery":                  Messages.BookTypeMystery,
	"romance":                  Messages.BookTypeRomance,
	"literature":               Messages.BookTypeLiterature,
	"women":                    Messages.BookTypeWomen,
	"poetry":                   Messages.BookTypePoetry,
	"drama":                    Messages.BookTypeDrama,
	"socialSciencesHumanities": Messages.BookTypeSocialSciencesHumanities,
	"nonfiction":               Messages.BookTypeNonfiction,
	"psychology":               Messages.BookTypePsychology,
	"history":                  Messages.BookTypeHistory,
	"philosophy":               Messages.BookTypePhilosophy,
	"biography":                Messages.BookTypeBiography,
	"religionSpirituality":     Messages.BookTypeReligionSpirituality,
	"scienceTechnology":        Messages.BookTypeScienceTechnology,
	"personalGrowth":           Messages.BookTypePersonalGrowth,
	"comics":                   Messages.BookTypeComics,
}

// LibraryBookTypeLabel labels the library’s built-in types in this language.
// Custom types keep the names chosen by the library owner.
func (m Messages) LibraryBookTypeLabel(id, fallback string) string {
	if id == "" {
		return m.BookTypesUncategorized()
	}
	if label := bookTypeLabels[id]; label != nil {
		return label(m)
	}
	return fallback
}

// LibraryBookStatusLabel labels a known, explicitly set reading status.
func (m Messages) LibraryBookStatusLabel(status string) string {
	switch status {
	case "want_to_read":
		return m.BookStatusWantToRead()
	case "reading":
		return m.BookStatusReading()
	case "read":
		return m.BookStatusRead()
	case "dropped":
		return m.BookStatusDropped()
	case "archived":
		return m.BookStatusArchived()
	default:
		return ""
	}
}

// LibraryLanguageName displays a catalogued language code in this language.
func (m Messages) LibraryLanguageName(code string) string {
	tag, err := language.Parse(code)
	if err != nil {
		return code
	}
	if name := display.Languages(language.Make(m.locale)).Name(tag); name != "" {
		return name
	}
	return code
}
