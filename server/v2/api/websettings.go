package api

import (
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"unicode/utf8"

	xhtml "golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

type persistedSiteSettings struct {
	Title  string `json:"title"`
	Footer string `json:"footer"`
}

// Settings are small, process-wide state. A single mutex also serializes handlers
// registered against the same settings file more than once in tests or wrappers.
var webSettingsMu sync.Mutex

func registerWebSettings(mux *http.ServeMux, site SiteConfig, owner func(*http.Request) bool) {
	read := func() (persistedSiteSettings, error) {
		current := persistedSiteSettings{Title: site.Title, Footer: site.Footer}
		if site.File == "" {
			return current, nil
		}
		data, err := os.ReadFile(site.File)
		if os.IsNotExist(err) {
			return current, nil
		}
		if err != nil {
			return current, err
		}
		if err := json.Unmarshal(data, &current); err != nil {
			return current, err
		}
		return current, nil
	}
	writeSettings := func(next persistedSiteSettings) error {
		if site.File == "" {
			return nil
		}
		data, err := json.Marshal(next)
		if err != nil {
			return err
		}
		dir := filepath.Dir(site.File)
		if err := os.MkdirAll(dir, 0700); err != nil {
			return err
		}
		f, err := os.CreateTemp(dir, ".site-settings-")
		if err != nil {
			return err
		}
		temp := f.Name()
		defer os.Remove(temp)
		if err = f.Chmod(0600); err == nil {
			_, err = f.Write(data)
		}
		if err == nil {
			err = f.Sync()
		}
		if closeErr := f.Close(); err == nil {
			err = closeErr
		}
		if err != nil {
			return err
		}
		return os.Rename(temp, site.File)
	}
	respond := func(w http.ResponseWriter, value any) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(value)
	}

	mux.HandleFunc("GET /api/site", func(w http.ResponseWriter, r *http.Request) {
		webSettingsMu.Lock()
		defer webSettingsMu.Unlock()
		current, err := read()
		if err != nil {
			http.Error(w, "could not read site settings", http.StatusInternalServerError)
			return
		}
		respond(w, map[string]any{"title": current.Title, "owner": owner(r), "footer": current.Footer})
	})
	mux.HandleFunc("PUT /admin/settings", func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var input struct {
			Title string `json:"title"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			http.Error(w, "invalid settings", http.StatusBadRequest)
			return
		}
		input.Title = strings.TrimSpace(input.Title)
		if input.Title == "" || utf8.RuneCountInString(input.Title) > 80 {
			http.Error(w, "invalid title", http.StatusBadRequest)
			return
		}
		webSettingsMu.Lock()
		defer webSettingsMu.Unlock()
		current, err := read()
		if err == nil {
			current.Title = input.Title
			err = writeSettings(current)
		}
		if err != nil {
			http.Error(w, "could not save site settings", http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("PUT /admin/settings/footer", func(w http.ResponseWriter, r *http.Request) {
		if !owner(r) {
			http.Error(w, "login required", http.StatusUnauthorized)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 32768)
		var input struct {
			HTML *string `json:"html"`
		}
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil || input.HTML == nil {
			http.Error(w, "页脚设置无效。", http.StatusBadRequest)
			return
		}
		footer, err := sanitizeWebFooter(*input.HTML)
		if err != nil || utf8.RuneCountInString(footer) > 4096 {
			http.Error(w, "页脚 HTML 无效或超过 4096 个字符。", http.StatusBadRequest)
			return
		}
		webSettingsMu.Lock()
		defer webSettingsMu.Unlock()
		current, err := read()
		if err == nil {
			current.Footer = footer
			err = writeSettings(current)
		}
		if err != nil {
			http.Error(w, "could not save site settings", http.StatusInternalServerError)
			return
		}
		respond(w, map[string]string{"html": footer})
	})
}

func sanitizeWebFooter(input string) (string, error) {
	context := &xhtml.Node{Type: xhtml.ElementNode, DataAtom: atom.Footer, Data: "footer"}
	nodes, err := xhtml.ParseFragment(strings.NewReader(input), context)
	if err != nil {
		return "", err
	}
	var safe strings.Builder
	for _, node := range nodes {
		writeWebFooterNode(&safe, node)
	}
	return strings.TrimSpace(safe.String()), nil
}

func writeWebFooterNode(out *strings.Builder, node *xhtml.Node) {
	if node.Type == xhtml.TextNode {
		out.WriteString(xhtml.EscapeString(node.Data))
		return
	}
	if node.Type != xhtml.ElementNode || node.Namespace != "" {
		return
	}
	name := node.Data
	switch node.DataAtom {
	case atom.Script, atom.Style, atom.Template, atom.Iframe, atom.Object:
		return
	case atom.Br:
		out.WriteString("<br>")
		return
	case atom.A:
		href, blank := "", false
		for _, attr := range node.Attr {
			switch attr.Key {
			case "href":
				link, err := url.Parse(strings.TrimSpace(attr.Val))
				if err == nil && (strings.EqualFold(link.Scheme, "http") || strings.EqualFold(link.Scheme, "https")) && link.Hostname() != "" {
					href = link.String()
				}
			case "target":
				blank = attr.Val == "_blank"
			}
		}
		if href == "" {
			name = ""
		} else {
			out.WriteString(`<a href="` + xhtml.EscapeString(href) + `"`)
			if blank {
				out.WriteString(` target="_blank" rel="noopener noreferrer"`)
			}
			out.WriteByte('>')
		}
	case atom.B, atom.Em, atom.I, atom.P, atom.Small, atom.Span, atom.Strong:
		out.WriteString("<" + name + ">")
	default:
		name = ""
	}
	for child := range node.ChildNodes() {
		writeWebFooterNode(out, child)
	}
	if name != "" {
		out.WriteString("</" + name + ">")
	}
}
