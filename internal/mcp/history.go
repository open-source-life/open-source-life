package mcp

import (
	"context"
	"encoding/json"
	"fmt"
	"path"
	"strings"

	"github.com/open-source-life/open-source-life/internal/model"
	"github.com/open-source-life/open-source-life/internal/wiki"
)

func (s *Server) toolMoveWikiPages(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		From  string `json:"from"`
		To    string `json:"to"`
		Moves []struct {
			From string `json:"from"`
			To   string `json:"to"`
		} `json:"moves"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	moves := in.Moves
	if len(moves) == 0 && in.From != "" && in.To != "" {
		moves = append(moves, struct {
			From string `json:"from"`
			To   string `json:"to"`
		}{From: in.From, To: in.To})
	}
	if len(moves) == 0 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Provide from/to or moves"})
	}
	results := make([]model.Object, 0, len(moves))
	for _, mv := range moves {
		from := stripWikiPrefix(mv.From)
		to := stripWikiPrefix(mv.To)
		if err := s.wiki.Rename(ctx, from, to); err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
		}
		cleanTo, _ := wiki.SafeRelPath(to)
		results = append(results, model.Object{
			"from": from,
			"to":   cleanTo,
			"id":   "wiki:" + cleanTo,
			"url":  s.wikiURL(cleanTo),
		})
	}
	return jsonResult(model.Object{"moved": results})
}

func (s *Server) toolDeleteWikiPages(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:delete"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path          string   `json:"path"`
		Paths         []string `json:"paths"`
		UserConfirmed bool     `json:"user_confirmed"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	targets := append([]string{}, in.Paths...)
	if strings.TrimSpace(in.Path) != "" {
		targets = append(targets, in.Path)
	}
	if len(targets) == 0 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Provide path or paths to delete"})
	}
	if len(targets) > 20 {
		return errorResult(&model.Error{Code: "invalid_request", Message: "At most 20 paths per delete call"})
	}
	cleanTargets := make([]string, 0, len(targets))
	for _, t := range targets {
		c, err := wiki.SafeRelPath(stripWikiPrefix(t))
		if err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
		}
		cleanTargets = append(cleanTargets, c)
	}
	if !in.UserConfirmed {
		return errorResult(&model.Error{
			Code:    "confirmation_required",
			Message: fmt.Sprintf("Deletion requires user_confirmed=true after confirming with the user. Targets: %s", strings.Join(cleanTargets, ", ")),
		})
	}
	for _, c := range cleanTargets {
		if err := s.wiki.Delete(ctx, c); err != nil {
			return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
		}
	}
	return jsonResult(model.Object{
		"status":  "deleted",
		"deleted": cleanTargets,
		"note":    "Deleted files remain recoverable from snapshot history via restore_wiki_version.",
	})
}

func (s *Server) toolCreateWikiFolder(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path string `json:"path"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	clean, err := wiki.SafeRelPath(stripWikiPrefix(in.Path))
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
	}
	if err := s.wiki.CreateDir(ctx, clean); err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
	}
	return jsonResult(model.Object{
		"status": "created",
		"path":   clean,
		"url":    s.wikiURL(clean),
	})
}

func (s *Server) toolListWikiBacklinks(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path  string `json:"path"`
		ID    string `json:"id"`
		Limit int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	target := stripWikiPrefix(in.Path)
	if target == "" {
		target = stripWikiPrefix(in.ID)
	}
	cleanTarget, err := wiki.SafeRelPath(target)
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: "Valid target path or id is required"})
	}
	limit := in.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	tree, err := s.wiki.ListTree(ctx, "")
	if err != nil {
		return errorResult(err)
	}
	backlinks := []model.Object{}
	for _, entry := range tree.Items {
		if entry.IsDir || strings.EqualFold(entry.Path, cleanTarget) || !strings.EqualFold(path.Ext(entry.Path), ".md") {
			continue
		}
		text, _, rerr := s.readWikiText(ctx, entry.Path, "")
		if rerr != nil {
			continue
		}
		props, _, body, _ := wiki.ParseMarkdownDoc(text)
		seenKind := map[string]bool{}
		for _, ref := range wiki.ExtractWikiLinks(body) {
			if !seenKind[ref.Kind] && wiki.LinkMatchesTarget(ref.Target, entry.Path, cleanTarget) {
				seenKind[ref.Kind] = true
				backlinks = append(backlinks, model.Object{
					"type": ref.Kind,
					"source": model.Object{
						"id":          "wiki:" + entry.Path,
						"path":        entry.Path,
						"title":       wiki.DisplayWikiTitle(entry.Path, props, body),
						"url":         s.wikiURL(entry.Path),
						"modified_at": entry.ModifiedAt,
					},
				})
			}
		}
		if len(backlinks) >= limit {
			break
		}
	}
	return jsonResult(model.Object{
		"target":    cleanTarget,
		"backlinks": backlinks,
	})
}

func (s *Server) toolGetWikiHistory(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:read"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path  string `json:"path"`
		ID    string `json:"id"`
		At    string `json:"at"`
		Limit int    `json:"limit"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	rel := stripWikiPrefix(in.Path)
	if rel == "" {
		rel = stripWikiPrefix(in.ID)
	}
	if in.At != "" && rel != "" {
		return s.fetchWikiFileResult(ctx, rel, fetchOptions{At: in.At})
	}
	snaps, err := s.wiki.Snapshots(ctx, rel, in.Limit)
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
	}
	return jsonResult(snaps)
}

func (s *Server) toolRestoreWikiVersion(ctx context.Context, principal Principal, rawArgs json.RawMessage) CallToolResult {
	if err := s.authorizeWiki(principal, "wiki:write"); err != nil {
		return errorResult(err)
	}
	var in struct {
		Path string `json:"path"`
		At   string `json:"at"`
	}
	if err := decodeArgs(rawArgs, &in); err != nil {
		return errorResult(err)
	}
	rel := stripWikiPrefix(in.Path)
	if rel == "" || strings.TrimSpace(in.At) == "" {
		return errorResult(&model.Error{Code: "invalid_request", Message: "path and at timestamp are required"})
	}
	entry, err := s.wiki.RestoreFile(ctx, rel, in.At)
	if err != nil {
		return errorResult(&model.Error{Code: "invalid_request", Message: err.Error()})
	}
	return jsonResult(model.Object{
		"status":      "restored",
		"id":          "wiki:" + entry.Path,
		"path":        entry.Path,
		"url":         s.wikiURL(entry.Path),
		"sha256":      entry.SHA256,
		"modified_at": entry.ModifiedAt,
	})
}
