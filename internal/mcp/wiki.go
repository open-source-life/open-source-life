package mcp

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

const (
	maxWikiReadBytes     = 4 << 20 // 4 MiB max text read via MCP
	maxWikiWriteBytes    = 4 << 20 // 4 MiB max text write via MCP
	maxWikiFileBytes     = 5 << 20 // 5 MiB max binary/image file read/upload via MCP
	defaultFetchMaxChars = 32000
	maxFetchMaxChars     = 200000
	maxSkillFiles        = 100
	setupMetaPrefKey     = "mcp_setup"
)

func (s *Server) nodeBaseURL() string {
	if u := strings.TrimRight(strings.TrimSpace(s.publicURL), "/"); u != "" {
		return u
	}
	return ""
}

func (s *Server) wikiURL(relPath string) string {
	clean := strings.TrimPrefix(strings.TrimSpace(relPath), "/")
	q := "?view=wiki"
	if clean != "" {
		q += "&path=" + url.QueryEscape(clean)
	}
	if base := s.nodeBaseURL(); base != "" {
		return base + "/" + q
	}
	return "/" + q
}

func (s *Server) requireWiki() error {
	if s.wiki == nil {
		return &model.Error{Code: "unavailable", Message: "Wiki store is unavailable on this node"}
	}
	return nil
}

func (s *Server) authorizeWiki(principal Principal, action string) error {
	if err := s.requireWiki(); err != nil {
		return err
	}
	if principal.AllowsWiki(action) {
		return nil
	}
	if !principal.IsAuthenticated() {
		return &model.Error{Code: "owner_required", Message: "Authentication required for Wiki operations"}
	}
	return &model.Error{Code: "source_owned", Message: fmt.Sprintf("Agent does not have '%s' permission", action)}
}

func (s *Server) readWikiText(ctx context.Context, relPath, at string) (string, wiki.FileEntry, error) {
	if err := s.requireWiki(); err != nil {
		return "", wiki.FileEntry{}, err
	}
	rc, entry, err := s.wiki.OpenFile(ctx, relPath, at)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", wiki.FileEntry{}, &model.Error{Code: "not_found", Message: "Wiki file not found: " + relPath}
		}
		return "", wiki.FileEntry{}, &model.Error{Code: "invalid_request", Message: err.Error()}
	}
	defer rc.Close()
	if wiki.IsXMindFile(entry.MIME, entry.Path) {
		data, err := io.ReadAll(io.LimitReader(rc, wiki.MaxXMindFileBytes+1))
		if err != nil {
			return "", wiki.FileEntry{}, err
		}
		if int64(len(data)) > wiki.MaxXMindFileBytes {
			return "", entry, &model.Error{Code: "payload_too_large", Message: "XMind file exceeds maximum parse size"}
		}
		wb, perr := wiki.ParseXMindBytes(data)
		if perr != nil {
			return "", entry, &model.Error{Code: "invalid_request", Message: fmt.Sprintf("Failed to parse XMind file %q: %v", entry.Path, perr)}
		}
		return wb.Markdown(), entry, nil
	}
	if wiki.IsConceptsFile(entry.MIME, entry.Path) {
		data, err := io.ReadAll(io.LimitReader(rc, wiki.MaxConceptsFileBytes+1))
		if err != nil {
			return "", wiki.FileEntry{}, err
		}
		if int64(len(data)) > wiki.MaxConceptsFileBytes {
			return "", entry, &model.Error{Code: "payload_too_large", Message: "Concepts file exceeds maximum parse size"}
		}
		drawing, perr := wiki.ParseConceptsBytes(data)
		if perr != nil {
			return "", entry, &model.Error{Code: "invalid_request", Message: fmt.Sprintf("Failed to parse Concepts file %q: %v", entry.Path, perr)}
		}
		return drawing.Markdown(entry.Name), entry, nil
	}
	data, err := io.ReadAll(io.LimitReader(rc, maxWikiReadBytes+1))
	if err != nil {
		return "", wiki.FileEntry{}, err
	}
	if len(data) > maxWikiReadBytes {
		return "", entry, &model.Error{Code: "payload_too_large", Message: "Wiki file exceeds 4 MiB text read limit"}
	}
	if !wiki.IsTextMIME(entry.MIME, entry.Path) && !utf8.Valid(data) {
		return "", entry, &model.Error{Code: "invalid_request", Message: fmt.Sprintf("File %q is binary (%s); use the file URL %s", entry.Path, entry.MIME, s.wikiURL(entry.Path))}
	}
	return string(data), entry, nil
}

func stripWikiPrefix(id string) string {
	id = strings.TrimSpace(id)
	id = strings.TrimPrefix(id, "wiki:")
	id = strings.TrimPrefix(id, "osl://wiki/file/")
	if decoded, err := url.PathUnescape(id); err == nil && decoded != "" {
		id = decoded
	}
	// Also accept direct node Wiki URLs like https://node/?view=wiki&path=...
	if strings.HasPrefix(id, "http://") || strings.HasPrefix(id, "https://") || strings.HasPrefix(id, "/?view=wiki") {
		if u, err := url.Parse(id); err == nil {
			if p := strings.TrimSpace(u.Query().Get("path")); p != "" {
				return p
			}
		}
	}
	return strings.TrimPrefix(id, "/")
}
