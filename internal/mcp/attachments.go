package mcp

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"strings"
	"unicode/utf8"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func isMCPImageMIME(mimeType string) bool {
	low := strings.ToLower(strings.TrimSpace(strings.Split(mimeType, ";")[0]))
	return low == "image/png" || low == "image/jpeg" || low == "image/webp" || low == "image/gif"
}

func (s *Server) toolGetWikiFileContent(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path string `json:"path"`
		ID   string `json:"id"`
		At   string `json:"at"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	rel := stripWikiPrefix(in.Path)
	if rel == "" {
		rel = stripWikiPrefix(in.ID)
	}
	if rel == "" {
		return errorResult(&model.Error{Code: "invalid_file", Message: "path or id is required"})
	}
	clean, err := wiki.SafeRelPath(rel)
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_file", Message: err.Error()})
	}
	rc, entry, err := s.wiki.OpenFile(ctx, clean, in.At)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return errorResult(&model.Error{Code: "file_not_found", Message: "Wiki file not found: " + clean})
		}
		return errorResult(&model.Error{Code: "invalid_file", Message: err.Error()})
	}
	defer rc.Close()

	data, err := io.ReadAll(io.LimitReader(rc, maxWikiFileBytes+1))
	if err != nil {
		return errorResult(err)
	}
	if len(data) > maxWikiFileBytes {
		return errorResult(&model.Error{
			Code:    "file_too_large",
			Message: fmt.Sprintf("File %q exceeds 5 MiB MCP read limit (%d bytes); access it directly at %s", entry.Path, entry.Size, s.wikiURL(entry.Path)),
		})
	}
	mimeType := entry.MIME
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	meta := model.Object{
		"id":          "wiki:" + entry.Path,
		"path":        entry.Path,
		"mime":        mimeType,
		"size":        len(data),
		"sha256":      entry.SHA256,
		"modified_at": entry.ModifiedAt,
		"url":         s.wikiURL(entry.Path),
	}

	if isMCPImageMIME(mimeType) {
		return CallToolResult{
			Content: []Content{{
				Type:     "image",
				Data:     base64.StdEncoding.EncodeToString(data),
				MimeType: mimeType,
			}},
			StructuredContent: meta,
		}
	}
	if wiki.IsXMindFile(mimeType, entry.Path) {
		if wb, perr := wiki.ParseXMindBytes(data); perr == nil {
			meta["format"] = "markdown_outline"
			return CallToolResult{
				Content: []Content{{
					Type:     "text",
					Text:     wb.Markdown(),
					MimeType: "text/markdown",
				}},
				StructuredContent: meta,
			}
		}
	}
	if wiki.IsConceptsFile(mimeType, entry.Path) {
		if thumbData, thumbMIME, thumbName, terr := wiki.ExtractConceptsThumbnail(data); terr == nil && isMCPImageMIME(thumbMIME) {
			meta["thumbnail"] = thumbName
			if drawing, perr := wiki.ParseConceptsBytes(data); perr == nil {
				meta["format"] = drawing.Format
				meta["strokes"] = len(drawing.Strokes)
				meta["layers"] = drawing.LayerCount
				if drawing.Background != "" {
					meta["background"] = drawing.Background
				}
			}
			return CallToolResult{
				Content: []Content{{
					Type:     "image",
					Data:     base64.StdEncoding.EncodeToString(thumbData),
					MimeType: thumbMIME,
				}},
				StructuredContent: meta,
			}
		}
		if drawing, perr := wiki.ParseConceptsBytes(data); perr == nil {
			return CallToolResult{
				Content: []Content{{
					Type:     "text",
					Text:     drawing.Markdown(entry.Name),
					MimeType: "text/markdown",
				}},
				StructuredContent: meta,
			}
		}
	}
	if wiki.IsTextMIME(mimeType, entry.Path) || utf8.Valid(data) {
		return CallToolResult{
			Content: []Content{{
				Type:     "text",
				Text:     string(data),
				MimeType: mimeType,
			}},
			StructuredContent: meta,
		}
	}
	return CallToolResult{
		Content: []Content{{
			Type: "resource",
			Resource: &EmbeddedResource{
				URI:      "osl://wiki/file/" + entry.Path,
				MimeType: mimeType,
				Blob:     base64.StdEncoding.EncodeToString(data),
			},
		}},
		StructuredContent: meta,
	}
}

func (s *Server) toolCreateWikiAttachment(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path          string `json:"path"`
		Filename      string `json:"filename"`
		Folder        string `json:"folder"`
		Content       string `json:"content"`
		ContentBase64 string `json:"content_base64"`
		MimeType      string `json:"mime_type"`
		Overwrite     bool   `json:"overwrite"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	hasText := in.Content != ""
	hasB64 := strings.TrimSpace(in.ContentBase64) != ""
	if hasText == hasB64 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Provide exactly one of content (UTF-8 text) or content_base64 (binary)"})
	}
	var payload []byte
	if hasText {
		if len(in.Content) > maxWikiWriteBytes {
			return errorResult(&model.Error{Code: "payload_too_large", Message: "Attachment text content exceeds 4 MiB limit"})
		}
		payload = []byte(in.Content)
	} else {
		decoded, err := base64.StdEncoding.DecodeString(strings.TrimSpace(in.ContentBase64))
		if err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: "Invalid base64 payload: " + err.Error()})
		}
		if len(decoded) > maxWikiFileBytes {
			return errorResult(&model.Error{Code: "payload_too_large", Message: "Attachment binary payload exceeds 5 MiB limit"})
		}
		payload = decoded
	}

	rel := stripWikiPrefix(in.Path)
	if rel == "" {
		fn := strings.TrimSpace(in.Filename)
		if fn == "" {
			return errorResult(&model.Error{Code: "invalid_request", Message: "path or filename is required"})
		}
		folder := strings.Trim(strings.TrimSpace(in.Folder), "/")
		if folder == "" {
			folder = CanonicalAttachmentsDir
		}
		rel = folder + "/" + path.Base(fn)
	}
	cleanPath, err := wiki.SafeRelPath(rel)
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
	}
	if !in.Overwrite {
		if rc, _, openErr := s.wiki.OpenFile(ctx, cleanPath, ""); openErr == nil {
			rc.Close()
			return errorResult(&model.Error{Code: "conflict", Message: fmt.Sprintf("Attachment %q already exists; set overwrite=true or pick another path", cleanPath)})
		}
	}
	written, err := s.wiki.WriteFile(ctx, cleanPath, bytes.NewReader(payload), in.MimeType)
	if err != nil {
		return errorResult(err)
	}
	return jsonResult(model.Object{
		"id":              "wiki:" + written.Path,
		"path":            written.Path,
		"url":             s.wikiURL(written.Path),
		"mime":            written.MIME,
		"size":            written.Size,
		"sha256":          written.SHA256,
		"modified_at":     written.ModifiedAt,
		"markdown_source": fmt.Sprintf("![[%s]]", written.Path),
	})
}
