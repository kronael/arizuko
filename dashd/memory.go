package main

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/kronael/arizuko/auth"
	"github.com/kronael/arizuko/diary"
)

const (
	maxFileBytes  = 1 << 20
	maxDirEntries = 100
)

var errEscape = errors.New("path escapes sandbox")

func readCapped(path string) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, false, err
	}
	truncated := len(data) > maxFileBytes
	if truncated {
		data = data[:maxFileBytes]
	}
	return data, truncated, nil
}

func safeJoin(base, leaf string) (string, error) {
	p := filepath.Join(base, leaf)
	real, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	if real != base && !strings.HasPrefix(real, base+string(filepath.Separator)) {
		return "", errEscape
	}
	return real, nil
}

func memoryPathAllowed(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "..") {
		return false
	}
	clean := filepath.Clean(rel)
	if clean != rel {
		return false
	}
	if clean == "MEMORY.md" || clean == ".claude/CLAUDE.md" || clean == "PERSONA.md" {
		return true
	}
	for _, sub := range []string{"diary/", "facts/", "users/", "episodes/"} {
		if strings.HasPrefix(clean, sub) && strings.HasSuffix(clean, ".md") &&
			!strings.ContainsAny(clean[len(sub):], "/") {
			return true
		}
	}
	return false
}

func parseMemoryPath(urlPath string) (string, string) {
	const prefix = "/dash/memory/"
	if !strings.HasPrefix(urlPath, prefix) {
		return "", ""
	}
	rest := strings.TrimPrefix(urlPath, prefix)
	for i := strings.IndexByte(rest, '/'); i >= 0; i = indexByteFrom(rest, '/', i+1) {
		folder := rest[:i]
		rel := rest[i+1:]
		if folder != "" && memoryPathAllowed(rel) {
			return folder, rel
		}
	}
	return "", ""
}

func indexByteFrom(s string, c byte, start int) int {
	if start > len(s) {
		return -1
	}
	if j := strings.IndexByte(s[start:], c); j >= 0 {
		return start + j
	}
	return -1
}

func (d *dash) openGroupRoot(folder string) (*os.Root, error) {
	root, err := os.OpenRoot(d.groupsDir)
	if err != nil {
		return nil, err
	}
	for _, part := range strings.Split(folder, string(filepath.Separator)) {
		info, err := root.Lstat(part)
		if err != nil || !info.IsDir() {
			// Closing the directory handle cannot affect the refusal.
			_ = root.Close()
			if err != nil {
				return nil, err
			}
			return nil, fmt.Errorf("invalid group directory %q: %w", folder, errEscape)
		}
		next, err := root.OpenRoot(part)
		if err != nil {
			// Closing the directory handle cannot affect the refusal.
			_ = root.Close()
			return nil, err
		}
		opened, err := next.Stat(".")
		// The child root remains open independently.
		_ = root.Close()
		if err != nil || !os.SameFile(info, opened) {
			// Closing the directory handle cannot affect the refusal.
			_ = next.Close()
			return nil, fmt.Errorf("group directory changed %q: %w", folder, errEscape)
		}
		root = next
	}
	return root, nil
}

func (d *dash) handleMemoryWrite(w http.ResponseWriter, r *http.Request) {
	folder, rel := parseMemoryPath(r.URL.Path)
	if folder == "" {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	if _, ok := d.requireAdmin(w, r, folder); !ok {
		return
	}
	root, err := d.openGroupRoot(folder)
	if err != nil {
		slog.Warn("memory write: resolve", "folder", folder, "rel", rel, "err", err)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// Closing the directory handle cannot affect the completed operation.
	defer root.Close() //nolint:errcheck
	if st, err := root.Lstat(rel); err == nil && st.Mode()&os.ModeSymlink != 0 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxFileBytes+1))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)
		return
	}
	if len(body) > maxFileBytes {
		http.Error(w, "payload too large", http.StatusRequestEntityTooLarge)
		return
	}
	if err := root.MkdirAll(filepath.Dir(rel), 0o755); err != nil {
		http.Error(w, "mkdir", http.StatusInternalServerError)
		return
	}
	tmp := filepath.Join(filepath.Dir(rel), ".memory-"+rand.Text())
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		http.Error(w, "write", http.StatusInternalServerError)
		return
	}
	_, writeErr := f.Write(body)
	closeErr := f.Close()
	if writeErr != nil || closeErr != nil {
		// Cleanup is best-effort after a failed write.
		_ = root.Remove(tmp)
		http.Error(w, "write", http.StatusInternalServerError)
		return
	}
	if err := root.Rename(tmp, rel); err != nil {
		// Cleanup is best-effort after a failed rename.
		_ = root.Remove(tmp)
		http.Error(w, "rename", http.StatusInternalServerError)
		return
	}
	slog.Info("memory write", "folder", folder, "rel", rel, "bytes", len(body))
	w.WriteHeader(http.StatusNoContent)
}

func (d *dash) handleMemoryDelete(w http.ResponseWriter, r *http.Request) {
	folder, rel := parseMemoryPath(r.URL.Path)
	if folder == "" {
		http.Error(w, "bad path", http.StatusBadRequest)
		return
	}
	if _, ok := d.requireAdmin(w, r, folder); !ok {
		return
	}
	root, err := d.openGroupRoot(folder)
	if err != nil {
		slog.Warn("memory delete: resolve", "folder", folder, "rel", rel, "err", err)
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	// Closing the directory handle cannot affect the completed operation.
	defer root.Close() //nolint:errcheck
	if st, err := root.Lstat(rel); err == nil && st.Mode()&os.ModeSymlink != 0 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if err := root.Remove(rel); err != nil {
		if os.IsNotExist(err) {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		slog.Warn("memory delete: remove", "path", rel, "err", err)
		http.Error(w, "remove", http.StatusInternalServerError)
		return
	}
	slog.Info("memory delete", "folder", folder, "rel", rel)
	w.WriteHeader(http.StatusNoContent)
}

func (d *dash) handleMemory(w http.ResponseWriter, r *http.Request) {
	allowed, _ := d.callerScope(r)
	selectedGroup := r.URL.Query().Get("group")

	if selectedGroup != "" && !visible(allowed, selectedGroup) {
		auth.Forbidden(w, "dashd", "You do not have access to "+selectedGroup+".")
		return
	}

	pageTopFor(w, r, "Memory")
	_, _ = fmt.Fprint(w, `<p class="dim">Browse per-group MEMORY.md, CLAUDE.md, diary, episodes, users, facts.</p>`)

	folders, err := d.foldersViaRoutd(r.Context())
	if err != nil {
		slog.Warn("memory: read groups via routd", "err", err)
		_, _ = fmt.Fprint(w, htmlBanner("err", "could not reach routd for the group list"))
	} else {
		_, _ = fmt.Fprint(w, `<form method="get" class="form-narrow">
<label class="dim" for="group">Group</label>
<select id="group" name="group" onchange="this.form.submit()">
<option value="">— select a group —</option>`)
		for _, folder := range folders {
			if !visible(allowed, folder) {
				continue
			}
			sel := ""
			if folder == selectedGroup {
				sel = ` selected`
			}
			_, _ = fmt.Fprintf(w, `<option value="%s"%s>%s</option>`,
				esc(folder),
				sel,
				esc(folder),
			)
		}
		_, _ = fmt.Fprint(w, `</select></form>`)
	}

	if selectedGroup != "" {
		d.renderMemorySection(w, selectedGroup)
	} else if err == nil {
		_, _ = fmt.Fprint(w, `<p class="empty">Select a group above to view its memory.</p>`)
	}

	pageClose(w, r)
}

func (d *dash) renderMemorySection(w http.ResponseWriter, folder string) {
	groupDir := filepath.Join(d.groupsDir, filepath.Clean(folder))
	if !strings.HasPrefix(groupDir, d.groupsDir+string(filepath.Separator)) &&
		groupDir != d.groupsDir {
		_, _ = fmt.Fprint(w, `<p>Invalid group path.</p>`)
		return
	}

	if real, err := filepath.EvalSymlinks(groupDir); err == nil {
		if real != d.groupsDir && !strings.HasPrefix(real, d.groupsDir+string(filepath.Separator)) {
			_, _ = fmt.Fprint(w, `<p>Invalid group path.</p>`)
			return
		}
		groupDir = real
	} else if !os.IsNotExist(err) {
		_, _ = fmt.Fprint(w, `<p>Invalid group path.</p>`)
		return
	}

	_, _ = fmt.Fprintf(w, `<p><a class="btn btn-secondary" href="/dav/%s/" target="_blank">Open workspace ↗</a></p>`,
		esc(folder))

	var memBuf strings.Builder
	renderCappedFile(&memBuf, groupDir, "MEMORY.md", true)
	_, _ = fmt.Fprint(w, htmlSection("MEMORY.md", memBuf.String()))

	var personaBuf strings.Builder
	renderCappedFile(&personaBuf, groupDir, "PERSONA.md", false)
	if s := personaBuf.String(); s != "" {
		_, _ = fmt.Fprint(w, s)
	}

	var claudeBuf strings.Builder
	renderCappedFile(&claudeBuf, groupDir, "CLAUDE.md", false)
	if s := claudeBuf.String(); s != "" {
		_, _ = fmt.Fprint(w, s)
	}

	renderEntries(w, groupDir, "diary", "Diary", true)
	renderEntries(w, groupDir, "episodes", "Episodes", false)
	renderEntries(w, groupDir, "users", "Users", false)
	renderEntries(w, groupDir, "facts", "Facts", false)
}

func renderCappedFile(w io.Writer, groupDir, leaf string, showMissing bool) {
	path, err := safeJoin(groupDir, leaf)
	if err != nil {
		if errors.Is(err, errEscape) {
			slog.Warn("memory: symlink escape", "file", leaf, "groupDir", groupDir)
			_, _ = fmt.Fprintf(w, `<p><em>%s unavailable (symlink escape)</em></p>`,
				esc(leaf))
			return
		}
		if os.IsNotExist(err) && showMissing {
			_, _ = fmt.Fprintf(w, `<p><em>%s not found</em></p>`, esc(leaf))
		}
		return
	}
	data, truncated, err := readCapped(path)
	if err != nil {
		slog.Warn("memory: read file", "err", err, "path", path)
		if showMissing {
			_, _ = fmt.Fprintf(w, `<p><em>%s read error</em></p>`, esc(leaf))
		}
		return
	}
	mtime := ""
	if info, err := os.Stat(path); err == nil {
		mtime = info.ModTime().Format("2006-01-02 15:04")
	}
	truncNote := ""
	if truncated {
		truncNote = fmt.Sprintf(" (truncated at %d bytes)", maxFileBytes)
	}
	if leaf == "MEMORY.md" {
		_, _ = fmt.Fprintf(w, `<p class="dim">%d bytes &middot; modified %s%s</p><pre>%s</pre>`,
			len(data), mtime, truncNote, esc(string(data)))
	} else {
		_, _ = fmt.Fprintf(w, `<details><summary>%s%s</summary><pre>%s</pre></details>`,
			esc(leaf), truncNote, esc(string(data)))
	}
}

func renderEntries(w io.Writer, groupDir, sub, title string, openDetails bool) {
	dirPath, err := safeJoin(groupDir, sub)
	if err != nil {
		if errors.Is(err, errEscape) {
			slog.Warn("memory: dir symlink escape", "sub", sub, "groupDir", groupDir)
		}
		return
	}
	entries, err := os.ReadDir(dirPath)
	if err != nil {
		return
	}
	var mdFiles []os.DirEntry
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".md") {
			mdFiles = append(mdFiles, e)
		}
	}
	if len(mdFiles) == 0 {
		return
	}
	total := len(mdFiles)
	limit := min(total, maxDirEntries)
	summaryLabel := fmt.Sprintf("%d files", total)
	if total > maxDirEntries {
		summaryLabel = fmt.Sprintf("%d files (showing newest %d)", total, maxDirEntries)
	}
	openAttr := ""
	if openDetails {
		openAttr = " open"
	}
	var items strings.Builder
	fmt.Fprintf(&items, `<details%s><summary>%s</summary><ul>`, openAttr, esc(summaryLabel))
	shown := 0
	for i := total - 1; i >= 0 && shown < limit; i-- {
		e := mdFiles[i]
		leafPath, err := safeJoin(dirPath, e.Name())
		if err != nil {
			if errors.Is(err, errEscape) {
				slog.Warn("memory: entry symlink escape", "file", e.Name(), "dir", dirPath)
			}
			continue
		}
		summary := mdSummary(leafPath)
		fmt.Fprintf(&items, `<li><b>%s</b> %s</li>`, esc(e.Name()), esc(summary))
		shown++
	}
	items.WriteString(`</ul></details>`)
	_, _ = fmt.Fprint(w, htmlSection(title, items.String()))
}

func mdSummary(path string) string {
	if s := diary.ExtractSummary(path); s != "" {
		return s
	}
	data, _, err := readCapped(path)
	if err != nil {
		return ""
	}
	for l := range strings.SplitSeq(string(data), "\n") {
		l = strings.TrimSpace(l)
		if l != "" && l != "---" {
			return l
		}
	}
	return ""
}
