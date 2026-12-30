// Package settings keeps the user's choices between runs, as JSON in the
// user's configuration folder.
package settings

import (
	"encoding/json"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"time"
)

// Settings are the choices Dalibre remembers.
type Settings struct {
	Library string   `json:"library"`
	Recent  []string `json:"recent"`
	// RecoveryDirectory holds new recovery snapshots. Existing records retain their paths.
	RecoveryDirectory string `json:"recoveryDirectory,omitempty"`
	// LibraryIDs are the folders of the libraries opened, by their ids,
	// for book links.
	LibraryIDs map[string]string `json:"libraryIds,omitempty"`
	// ListView preserves the existing grid/list preference. BookViewMode
	// stores the cover choice when that preference is not used.
	ListView     bool     `json:"listView"`
	BookViewMode BookView `json:"bookView,omitempty"`
	HideDetail   bool     `json:"hideDetail"`
	Sort         int      `json:"sort"`
	Descending   bool     `json:"descending"`
	// HideGridBookStatus disables status labels in the grid layout.
	HideGridBookStatus bool `json:"hideGridBookStatus,omitempty"`
	// KeepNames names books' folders and files in the script of their
	// titles and authors, not calibre's ASCII transliteration.
	KeepNames bool `json:"keepNames,omitempty"`
	// ListColumns is how the user laid out the list view's columns.
	ListColumns ListColumns `json:"listColumns,omitzero"`
	// EditorSidebar is the width of the book editor's sidebar the user
	// dragged it to; 0 is the default.
	EditorSidebar float32 `json:"editorSidebar,omitempty"`
	// ReaderFontSize is the last reading text scale in percent, with 0 using the default.
	ReaderFontSize       int               `json:"readerFontSize,omitempty"`
	ReaderSidebarWidth   int               `json:"readerSidebarWidth,omitempty"`
	ReaderContentsHidden bool              `json:"readerContentsHidden,omitempty"`
	ReaderPageMode       string            `json:"readerPageMode,omitempty"`
	ReaderWritingModes   map[string]string `json:"readerWritingModes,omitempty"`
	ReaderLineColor      string            `json:"readerLineColor,omitempty"`
	ReaderMarkColor      string            `json:"readerMarkColor,omitempty"`
	ReadingEffort        string            `json:"readingEffort,omitempty"`
	Assistant            ReadingService    `json:"assistant,omitzero"`
	PromptLayout         PromptLayout      `json:"promptLayout,omitzero"`
	WebDAV               ReadingService    `json:"webdav,omitzero"`
	ReadingDevice        string            `json:"readingDevice,omitempty"`
	// Language is the language the user chose Dalibre to show, a tag of
	// its catalogs; "" follows the system's.
	Language string `json:"language,omitempty"`
	// Appearance is "light" or "dark" when the user chose one; "" follows
	// the system's.
	Appearance string `json:"appearance,omitempty"`
	// GetBooksSource is the source Get books searched last: a plugin id,
	// or "*" for all.
	GetBooksSource string `json:"getBooksSource,omitempty"`
	// Plugins are what the user decided about each plugin, by id.
	Plugins map[string]*PluginState `json:"plugins,omitempty"`
	// ToolSource is where the user last chose to get a plugin's tool from
	// ("download", "brew", …): the choice offered first next time.
	ToolSource string `json:"toolSource,omitempty"`
	// UpdatesChecked is when plugins installed from GitHub were last
	// checked for updates.
	UpdatesChecked time.Time `json:"updatesChecked,omitzero"`
	// OPDS is the catalogs the user added and sharing the library.
	OPDS OPDS `json:"opds,omitzero"`
	// AppUpdates is how Dalibre keeps itself up to date.
	AppUpdates AppUpdates `json:"appUpdates,omitzero"`
	// Keep skipped releases and the last successful check independent per feed.
	LiteUpdates AppUpdates `json:"liteUpdates,omitzero"`
	// MCP is serving the library to the user's agents.
	MCP MCP `json:"mcp,omitzero"`
	// AIMemoryLibraries contains the library UUIDs whose AI memories the user
	// has chosen to share with agents.
	AIMemoryLibraries map[string]bool `json:"aiMemoryLibraries,omitempty"`
	// PDFAI holds the optional PDF recognition service. KeyID refers to the
	// system credential store and is never the API key itself.
	PDFAI PDFAI `json:"pdfAI,omitzero"`
	// Wireless is letting readers connect as they connect to calibre,
	// to be sent books.
	Wireless Wireless `json:"wireless,omitzero"`
	// Export is what the user chose last when exporting books to a
	// folder.
	Export Export `json:"export,omitzero"`
	// Email is emailing books to Kindles.
	Email Email `json:"email,omitzero"`
	// BOOXAddress is the BOOXDrop address displayed by the reader.
	BOOXAddress string `json:"booxAddress,omitempty"`

	path string
}

// ReadingService contains only connection metadata. A remembered credential
// is looked up separately using service, endpoint and account.
type ReadingService struct {
	Enabled        bool   `json:"enabled,omitempty"`
	Endpoint       string `json:"endpoint,omitempty"`
	Local          bool   `json:"local,omitempty"`
	RequiresSecret bool   `json:"requiresSecret,omitempty"`
	Account        string `json:"account,omitempty"`
	Model          string `json:"model,omitempty"`
	Space          string `json:"space,omitempty"`
	// UsePDFAPI borrows the saved PDF credential for this exact endpoint.
	// The reading model and opt-in remain independent.
	UsePDFAPI bool `json:"usePdfApi,omitempty"`
	// KeyID distinguishes replacement keys while an older connection remains active.
	KeyID string `json:"keyId,omitempty"`
}

type PDFAI struct {
	BaseURL string `json:"baseUrl"`
	Model   string `json:"model"`
	KeyID   string `json:"keyId,omitempty"`
	// Only a persistent, independently configured reader can supply a key.
	UseAssistant bool `json:"useAssistant,omitempty"`
}

// BookView identifies a layout for a collection of books.
type BookView string

const (
	BookViewGrid  BookView = "grid"
	BookViewList  BookView = "list"
	BookViewCover BookView = "cover"
)

// BookView returns the saved layout, defaulting to the grid.
func (s *Settings) BookView() BookView {
	if s.ListView {
		return BookViewList
	}
	if s.BookViewMode == BookViewCover {
		return BookViewCover
	}
	return BookViewGrid
}

// SetBookView updates the layout while retaining the grid/list preference
// understood by earlier releases.
func (s *Settings) SetBookView(mode BookView) {
	s.ListView = mode == BookViewList
	s.BookViewMode = ""
	if mode == BookViewCover {
		s.BookViewMode = BookViewCover
	}
}

// Email is the Kindles books are emailed to and the account they are
// sent from. The password isn't here: it is kept in the system's
// credential store.
type Email struct {
	Kindles []*Kindle `json:"kindles,omitempty"`
	Host    string    `json:"host,omitempty"`
	Port    int       `json:"port,omitempty"` // 587 when 0
	// Security is email.Security; "" picks by the port.
	Security string `json:"security,omitempty"`
	From     string `json:"from,omitempty"`
}

// ListColumns is the list view's columns as the user laid them out, by
// column id. The zero value is the default layout.
type ListColumns struct {
	// Show is the columns the user showed or hid, against whether the
	// list shows them by default.
	Show map[string]bool `json:"show,omitempty"`
	// Order and Widths are the order the user dragged the columns into
	// and the widths they gave them, hidden columns' included.
	Order  []string           `json:"order,omitempty"`
	Widths map[string]float32 `json:"widths,omitempty"`
}

// Kindle is a Kindle's Send to Kindle address.
type Kindle struct {
	Name    string `json:"name,omitempty"`
	Address string `json:"address,omitempty"`
}

// DefaultEmailPort is the port mail is sent on unless the user picks
// another.
const DefaultEmailPort = 587

// ServerPort is the port mail is sent on.
func (e Email) ServerPort() int {
	if e.Port <= 0 || e.Port > 65535 {
		return DefaultEmailPort
	}
	return e.Port
}

// Export is the Export to folder dialog's last answers.
type Export struct {
	Folder   string `json:"folder,omitempty"`
	Template string `json:"template,omitempty"`
	// Unchecked are the formats the user unchecked, upper case.
	Unchecked []string `json:"unchecked,omitempty"`
	// Policy is export.Policy: keep both, replace, skip.
	Policy int  `json:"policy,omitempty"`
	ASCII  bool `json:"ascii,omitempty"`
	Extras bool `json:"extras,omitempty"`
}

// AppUpdates is what the user chose about new versions of Dalibre.
type AppUpdates struct {
	// Manual turns the automatic checks off.
	Manual bool `json:"manual,omitempty"`
	// Beta offers prereleases too.
	Beta bool `json:"beta,omitempty"`
	// Checked is when the last check succeeded.
	Checked time.Time `json:"checked,omitzero"`
	// Skipped is the version the user chose to skip: automatic checks
	// don't offer it again.
	Skipped string `json:"skipped,omitempty"`
}

// OPDS is what the user set up of OPDS. Passwords aren't here: they are
// kept in the system's credential store.
type OPDS struct {
	Catalogs     []*Catalog `json:"catalogs,omitempty"`
	BookViewMode BookView   `json:"bookView,omitempty"`
	// NotInGetBooks keeps catalogs out of Get books' sources.
	NotInGetBooks bool  `json:"notInGetBooks,omitempty"`
	Share         Share `json:"share,omitzero"`
}

// BookView returns the saved OPDS layout, defaulting to its existing list.
func (o *OPDS) BookView() BookView {
	switch o.BookViewMode {
	case BookViewGrid, BookViewCover:
		return o.BookViewMode
	default:
		return BookViewList
	}
}

// SetBookView updates the layout for all OPDS catalogs on this client.
func (o *OPDS) SetBookView(mode BookView) {
	switch mode {
	case BookViewGrid, BookViewCover:
		o.BookViewMode = mode
	default:
		o.BookViewMode = ""
	}
}

// Catalog is an OPDS catalog the user added.
type Catalog struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	URL      string `json:"url"`
	Username string `json:"username,omitempty"`
	// LocalNetwork lets Dalibre reach this computer and the local network
	// for this catalog: it is a server at home.
	LocalNetwork bool `json:"localNetwork,omitempty"`
}

// Share is sharing the open library as an OPDS catalog on the network.
type Share struct {
	On       bool   `json:"on,omitempty"`
	Port     int    `json:"port,omitempty"` // DefaultSharePort when 0
	Username string `json:"username,omitempty"`
	// Password asks readers for the username and password.
	Password bool `json:"password,omitempty"`
}

// DefaultSharePort is where the library is shared unless the user picks
// another port.
const DefaultSharePort = 8080

// SharePort is the port the library is shared on.
func (s Share) SharePort() int {
	if s.Port <= 0 || s.Port > 65535 {
		return DefaultSharePort
	}
	return s.Port
}

// Catalog returns the catalog id, nil when there is none.
func (o *OPDS) Catalog(id string) *Catalog {
	for _, c := range o.Catalogs {
		if c.ID == id {
			return c
		}
	}
	return nil
}

// MCP is serving the open library to the user's own agents over the
// Model Context Protocol, on this computer only.
type MCP struct {
	On   bool `json:"on,omitempty"`
	Port int  `json:"port,omitempty"` // DefaultMCPPort when 0
	// ReadOnly keeps agents from editing, adding and removing books; they
	// have every tool otherwise.
	ReadOnly bool `json:"readOnly,omitempty"`
	// Token is what agents send to be let in; made when the server first
	// starts. The stdio bridge reads it from here.
	Token string `json:"token,omitempty"`
}

// DefaultMCPPort is where the MCP server listens unless the user picks
// another port.
const DefaultMCPPort = 8765

// AllowsChanges reports whether agents may change the library.
func (m MCP) AllowsChanges() bool { return !m.ReadOnly }

// ServerPort is the port the MCP server listens on.
func (m MCP) ServerPort() int {
	if m.Port <= 0 || m.Port > 65535 {
		return DefaultMCPPort
	}
	return m.Port
}

// Wireless is calibre's wireless device connection, served for readers
// such as KOReader's calibre plugin.
type Wireless struct {
	On bool `json:"on,omitempty"`
	// Port is the port readers connect to; 0 is calibre's, 9090, or any
	// free one when it is taken.
	Port int `json:"port,omitempty"`
	// Password asks readers for the password, which is kept in the
	// system's credential store.
	Password bool `json:"password,omitempty"`
}

// PluginState is what the user decided about a plugin.
type PluginState struct {
	Disabled bool `json:"disabled,omitempty"`
	// Granted are the permissions the user granted; nil until they do.
	// A plugin asking for more than was granted isn't loaded until the
	// user grants it again.
	Granted *Grant            `json:"granted,omitempty"`
	Values  map[string]string `json:"values,omitempty"` // the plugin's settings
	// Answers are the last answers to its actions' forms that ask to be
	// remembered, by action id and field key.
	Answers map[string]map[string]any `json:"answers,omitempty"`
	// Source is where the plugin was installed from, when it can be
	// updated from there; nil for one installed from a file.
	Source *PluginSource `json:"source,omitempty"`
	// Path is the folder a plugin is linked from: it loads from there,
	// as the folder is, instead of from a copy in the plugins folder, and
	// reloads when the folder's files change. "" for an installed plugin.
	Path string `json:"path,omitempty"`
	// Tools are where each of the plugin's tools comes from, by tool id;
	// a tool missing here was never chosen.
	Tools map[string]*ToolChoice `json:"tools,omitempty"`
}

// ToolChoice is where a plugin's tool comes from: Source is "download"
// (Dalibre's own download of the pinned build), a package manager
// ("brew", "winget", "scoop"), or "file", with Path the file the user
// chose.
type ToolChoice struct {
	Source string `json:"source"`
	Path   string `json:"path,omitempty"`
}

// PluginSource is the GitHub repository a plugin came from, and what of
// it the plugin follows.
type PluginSource struct {
	Repo string `json:"repo"` // owner/name
	// Branch is the branch followed; "" follows releases.
	Branch string `json:"branch,omitempty"`
	// Ref is what is installed: a release's tag, or a commit.
	Ref string `json:"ref"`
	// Auto installs an update that asks for nothing new by itself.
	Auto bool `json:"auto,omitempty"`
	// Marketplace is true for a plugin installed from the Marketplace: its
	// updates are the versions the Marketplace lists, and Ref the version
	// installed.
	Marketplace bool `json:"marketplace,omitempty"`
}

// Grant is the permissions granted to a plugin, as its manifest has them.
type Grant struct {
	Hosts        []string `json:"hosts"`
	LocalNetwork bool     `json:"localNetwork,omitempty"`
	Library      string   `json:"library,omitempty"`
	Device       bool     `json:"device,omitempty"`
	// Covers is "any" when it may load covers from any website.
	Covers string `json:"covers,omitempty"`
	// Open is "any" when it may open any website in the browser.
	Open string `json:"open,omitempty"`
	// Tools are the tools the user let it run, as plugin.Tool.Identity
	// names them, by id: a version and a build.
	Tools map[string]string `json:"tools,omitempty"`
}

// Plugin returns the state of plugin id, creating it.
func (s *Settings) Plugin(id string) *PluginState {
	if s.Plugins == nil {
		s.Plugins = map[string]*PluginState{}
	}
	if s.Plugins[id] == nil {
		s.Plugins[id] = &PluginState{}
	}
	return s.Plugins[id]
}

// MaxRecent is how many libraries Recent keeps.
const MaxRecent = 6

// DefaultPath is settings.json in the user's configuration folder.
func DefaultPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "Dalibre", "settings.json")
}

// Load reads the settings at path; missing or unreadable settings give
// the defaults. An empty path keeps the settings in memory only.
func Load(path string) *Settings {
	s := &Settings{Descending: true, path: path}
	if path != "" {
		if data, err := os.ReadFile(path); err == nil {
			_ = json.Unmarshal(data, s)
		}
	}
	maps.DeleteFunc(s.Plugins, func(_ string, state *PluginState) bool { return state == nil })
	s.OPDS.Catalogs = slices.DeleteFunc(s.OPDS.Catalogs, func(c *Catalog) bool { return c == nil })
	s.Email.Kindles = slices.DeleteFunc(s.Email.Kindles, func(k *Kindle) bool { return k == nil })
	return s
}

// Save writes the settings where they were loaded from.
func (s *Settings) Save() error {
	if s.path == "" {
		return nil
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	// A separate, private file for each write keeps concurrent app instances
	// from truncating or publishing another writer's temporary file.
	tmp, err := os.CreateTemp(filepath.Dir(s.path), ".settings-*.tmp")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); closeErr != nil && err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		err = os.Rename(tmp.Name(), s.path)
		if runtime.GOOS != "windows" || !errors.Is(err, os.ErrPermission) || attempt == 4 {
			return err
		}
		// Windows can refuse replacement while another reader or saver is
		// finishing an operation on the destination.
		time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
	}
}

// Opened records root, whose library's id is id, as the library in use,
// first among the recent ones.
func (s *Settings) Opened(root, id string) {
	if id != "" {
		if s.LibraryIDs == nil {
			s.LibraryIDs = map[string]string{}
		}
		// A folder holds one library: one made there again has a new id.
		maps.DeleteFunc(s.LibraryIDs, func(_, r string) bool { return r == root })
		s.LibraryIDs[id] = root
	}
	s.Library = root
	s.Recent = append([]string{root}, slices.DeleteFunc(s.Recent, func(r string) bool { return r == root })...)
	if len(s.Recent) > MaxRecent {
		s.Recent = s.Recent[:MaxRecent]
	}
}
