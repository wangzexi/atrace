package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/wangzexi/atrace/server/v2/store"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strings"
)

var page = template.Must(template.New("page").Parse(`<!doctype html><meta charset="utf-8"><title>{{.Title}}</title><h1>{{.Title}}</h1>{{range .Entries}}<article><p>{{.Text}}</p>{{range .Blobs}}<a href="/media/{{.SHA256}}">{{.Name}}</a>{{end}}</article>{{end}}`))

// stripJPEG removes application and comment metadata while retaining the compressed image stream.
func stripJPEG(b []byte) ([]byte, error) {
	if len(b) < 2 || b[0] != 0xff || b[1] != 0xd8 {
		return nil, fmt.Errorf("invalid JPEG")
	}
	out := append([]byte{}, b[:2]...)
	i := 2
	for i < len(b) {
		start := i
		if b[i] != 0xff {
			return nil, fmt.Errorf("invalid JPEG marker")
		}
		for i < len(b) && b[i] == 0xff {
			i++
		}
		if i >= len(b) {
			return nil, io.ErrUnexpectedEOF
		}
		marker := b[i]
		i++
		if marker == 0xd9 {
			out = append(out, b[start:i]...)
			return out, nil
		}
		if marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7) {
			out = append(out, b[start:i]...)
			continue
		}
		if i+2 > len(b) {
			return nil, io.ErrUnexpectedEOF
		}
		n := int(b[i])<<8 | int(b[i+1])
		if n < 2 || i+n > len(b) {
			return nil, io.ErrUnexpectedEOF
		}
		if !(marker >= 0xe0 && marker <= 0xef) && marker != 0xfe {
			out = append(out, b[start:i+n]...)
		}
		i += n
		if marker == 0xda {
			// Entropy-coded data uses FF00 escaping and restart markers. A
			// later marker can begin another scan or carry metadata.
			start = i
			for i < len(b) {
				if b[i] != 0xff {
					i++
					continue
				}
				j := i + 1
				for j < len(b) && b[j] == 0xff {
					j++
				}
				if j >= len(b) {
					return nil, io.ErrUnexpectedEOF
				}
				if b[j] == 0 || (b[j] >= 0xd0 && b[j] <= 0xd7) {
					i = j + 1
					continue
				}
				break
			}
			out = append(out, b[start:i]...)
		}
	}
	return nil, io.ErrUnexpectedEOF
}
func ExportStatic(ctx context.Context, st *store.Store, outDir string) error {
	clean := filepath.Clean(outDir)
	if outDir == "" || clean == "." || clean == string(filepath.Separator) {
		return fmt.Errorf("invalid export directory")
	}
	// Remove the previous export first so failures cannot retain revoked data.
	if err := os.RemoveAll(clean); err != nil {
		return err
	}
	pubs, err := st.ListPublications(ctx)
	if err != nil {
		return err
	}
	parent := filepath.Dir(filepath.Clean(outDir))
	if err = os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	tmp, err := os.MkdirTemp(parent, ".atrace-export-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	for _, d := range []string{"p", "media"} {
		if err = os.MkdirAll(filepath.Join(tmp, d), 0755); err != nil {
			return err
		}
	}
	write := func(path string, b []byte) error { return os.WriteFile(filepath.Join(tmp, path), b, 0644) }
	idx, err := json.Marshal(pubs)
	if err != nil {
		return err
	}
	if err = write("index.json", idx); err != nil {
		return err
	}
	var index strings.Builder
	index.WriteString("<!doctype html><meta charset=\"utf-8\"><ul>")
	for _, p := range pubs {
		var snap store.Snapshot
		if err = json.Unmarshal(p.Snapshot, &snap); err != nil {
			return err
		}
		var html bytes.Buffer
		if err = page.Execute(&html, snap); err != nil {
			return err
		}
		if err = write(filepath.Join("p", p.Ref+".html"), html.Bytes()); err != nil {
			return err
		}
		if err = write(filepath.Join("p", p.Ref+".json"), p.Snapshot); err != nil {
			return err
		}
		if p.Alias != nil {
			if err = os.Mkdir(filepath.Join(tmp, *p.Alias), 0755); err != nil {
				return err
			}
			if err = write(filepath.Join(*p.Alias, "index.html"), html.Bytes()); err != nil {
				return err
			}
		}
		index.WriteString(`<li><a href="/p/` + template.HTMLEscapeString(p.Ref) + `.html">` + template.HTMLEscapeString(snap.Title) + `</a></li>`)
		for _, entry := range snap.Entries {
			for _, blob := range entry.Blobs {
				if blob.Kind == "draft" || blob.SHA256 == "" {
					continue
				}
				f, e := st.OpenBlob(blob.SHA256)
				if e != nil {
					return e
				}
				b, e := io.ReadAll(f)
				f.Close()
				if e != nil {
					return e
				}
				if len(b) >= 2 && b[0] == 0xff && b[1] == 0xd8 {
					b, e = stripJPEG(b)
					if e != nil {
						return e
					}
				}
				if e = write(filepath.Join("media", blob.SHA256), b); e != nil {
					return e
				}
			}
		}
	}
	index.WriteString("</ul>")
	if err = write("index.html", []byte(index.String())); err != nil {
		return err
	}
	if err = os.RemoveAll(outDir); err != nil {
		return err
	}
	return os.Rename(tmp, outDir)
}
