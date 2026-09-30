package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// NewMailCmd returns the mail command with subcommands list/show/thread/search/move.
func NewMailCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "mail",
		Short: "Browse your Outlook inbox",
		Long:  "Browse your Outlook inbox.",
	}
	cmd.AddCommand(
		newMailListCmd(),
		newMailSentCmd(),
		newMailShowCmd(),
		newMailThreadCmd(),
		newMailSearchCmd(),
		newMailAttachmentCmd(),
		newMailMoveCmd(),
		newMailFoldersCmd(),
	)
	return cmd
}

// ── list ────────────────────────────────────────────────────────────────────

func newMailListCmd() *cobra.Command {
	var (
		sinceStr  string
		beforeStr string
		unread    bool
		limit     int
		cursor    string
		folder    string
		profile   string
		asJSON    bool
		origID    bool
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List recent inbox messages",
		Long: `List recent messages from your inbox, newest first.

Conversations are deduplicated: only the newest message of each thread is
shown. The footer notes how many earlier messages exist in each thread —
expand with "teamscli mail thread <ref>".`,
		Example: `  teamscli mail list
  teamscli mail list --unread --limit 50
  teamscli mail list --since 7d
  teamscli mail list --json | jq '.subject'`,
		RunE: func(c *cobra.Command, args []string) error {
			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache := cacheFor(profile)

			// Resolve cursor:XXXXXXXX → raw URL before use.
			resolvedCursor := cursor
			if cache != nil && strings.HasPrefix(cursor, "cursor:") {
				short := strings.TrimPrefix(cursor, "cursor:")
				if raw, err := cache.ResolveCursor(short); err == nil {
					resolvedCursor = raw
				}
			}

			opts := graph.ListMessagesOptions{Limit: limit, Unread: unread, Cursor: resolvedCursor}
			if sinceStr != "" {
				t, err := graph.ParseDateFlag(sinceStr)
				if err != nil {
					return fmt.Errorf("--since: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
				opts.Since = t
			}
			if beforeStr != "" {
				t, err := graph.ParseDateFlag(beforeStr)
				if err != nil {
					return fmt.Errorf("--before: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
				opts.Before = t
			}

			resolvedFolder, err := resolveMailFolder(folder, cache)
			if err != nil {
				return err
			}
			if resolvedFolder != "" {
				opts.Folder = resolvedFolder
			}
			if folder != "" {
				opts.FolderLabel = folder
			}

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			// Fetch folder metadata (total count) when a specific folder is targeted.
			if resolvedFolder != "" {
				if f, err := graph.GetFolder(context.Background(), client, resolvedFolder); err == nil {
					opts.FolderTotal = f.TotalItemCount
				}
				// Non-fatal: missing total is fine — we just omit it from output.
			}

			msgs, nextLink, err := graph.ListMessages(context.Background(), client, opts)
			if err != nil {
				return err
			}

			// Upsert IDs as side-effect.
			for _, m := range msgs {
				graph.UpsertMailIDs(cache, m)
			}

			// Store nextLink as a short opaque cursor before emitting.
			emitCursor := nextLink
			if cache != nil && nextLink != "" {
				if short := cache.StoreCursor(nextLink); short != "" {
					emitCursor = "cursor:" + short
				}
			}

			out := c.OutOrStdout()
			if asJSON {
				return mailListJSON(out, msgs, emitCursor, cache)
			}
			graph.FormatMailList(out, msgs, emitCursor, cache, origID, opts, "teamscli mail list")
			return nil
		},
	}

	cmd.Flags().StringVar(&sinceStr, "since", "", "lower bound (YYYY-MM-DD, Nd/Nw/Nm/Ny, today, weekday)")
	cmd.Flags().StringVar(&beforeStr, "before", "", "upper bound (same formats)")
	cmd.Flags().BoolVar(&unread, "unread", false, "only return unread messages")
	cmd.Flags().IntVar(&limit, "limit", 20, "max conversations per page")
	cmd.Flags().StringVar(&cursor, "cursor", "", "pagination cursor from a previous --json response")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	cmd.Flags().StringVar(&folder, "in", "", "list messages in a specific folder (well-known alias, folder:<id>, or raw Graph folder ID; default inbox)")
	return cmd
}

func mailListJSON(w io.Writer, msgs []graph.MailMessage, nextLink string, cache *idcache.Cache) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, m := range msgs {
		j := graph.FormatMailMessageJSON(m, false, true)
		if err := enc.Encode(j); err != nil {
			return err
		}
	}
	return graph.WritePagination(w, nextLink)
}

// ── sent ─────────────────────────────────────────────────────────────────────

func newMailSentCmd() *cobra.Command {
	var (
		sinceStr  string
		beforeStr string
		limit     int
		cursor    string
		profile   string
		asJSON    bool
		origID    bool
	)

	cmd := &cobra.Command{
		Use:   "sent",
		Short: "List recent sent messages",
		Long: `List recent messages from your Sent Items folder, newest first.

Conversations are deduplicated: only the newest message of each thread is
shown. The footer notes how many earlier messages exist in each thread —
expand with "teamscli mail thread <ref>".`,
		Example: `  teamscli mail sent
  teamscli mail sent --limit 50
  teamscli mail sent --since 7d
  teamscli mail sent --json | jq '.subject'`,
		RunE: func(c *cobra.Command, args []string) error {
			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache := cacheFor(profile)

			// Resolve cursor:XXXXXXXX → raw URL before use.
			resolvedCursor := cursor
			if cache != nil && strings.HasPrefix(cursor, "cursor:") {
				short := strings.TrimPrefix(cursor, "cursor:")
				if raw, err := cache.ResolveCursor(short); err == nil {
					resolvedCursor = raw
				}
			}

			opts := graph.ListMessagesOptions{Limit: limit, Folder: "sentitems", Cursor: resolvedCursor}
			if sinceStr != "" {
				t, err := graph.ParseDateFlag(sinceStr)
				if err != nil {
					return fmt.Errorf("--since: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
				opts.Since = t
			}
			if beforeStr != "" {
				t, err := graph.ParseDateFlag(beforeStr)
				if err != nil {
					return fmt.Errorf("--before: %w; use YYYY-MM-DD, 'today', or '7d'", err)
				}
				opts.Before = t
			}

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			msgs, nextLink, err := graph.ListMessages(context.Background(), client, opts)
			if err != nil {
				return err
			}

			// Upsert IDs as side-effect.
			for _, m := range msgs {
				graph.UpsertMailIDs(cache, m)
			}

			// Store nextLink as a short opaque cursor before emitting.
			emitCursor := nextLink
			if cache != nil && nextLink != "" {
				if short := cache.StoreCursor(nextLink); short != "" {
					emitCursor = "cursor:" + short
				}
			}

			out := c.OutOrStdout()
			if asJSON {
				return mailListJSON(out, msgs, emitCursor, cache)
			}
			graph.FormatMailList(out, msgs, emitCursor, cache, origID, opts, "teamscli mail sent")
			return nil
		},
	}

	cmd.Flags().StringVar(&sinceStr, "since", "", "lower bound (YYYY-MM-DD, Nd/Nw/Nm/Ny, today, weekday)")
	cmd.Flags().StringVar(&beforeStr, "before", "", "upper bound (same formats)")
	cmd.Flags().IntVar(&limit, "limit", 20, "max conversations per page")
	cmd.Flags().StringVar(&cursor, "cursor", "", "pagination cursor from a previous --json response")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	return cmd
}

// ── show ────────────────────────────────────────────────────────────────────

func newMailShowCmd() *cobra.Command {
	var (
		rawHTML  bool
		threaded bool
		profile  string
		asJSON   bool
		origID   bool
	)

	cmd := &cobra.Command{
		Use:   "show <ref>",
		Short: "Print one email (header + body as Markdown)",
		Long: `Print one email. Body is converted from HTML to Markdown for LLM-friendly
output. Pass --html to print the raw HTML body instead.

Pass --threaded to print every message in the same conversation, oldest
first; equivalent to "teamscli mail thread <ref>" but takes a message ref
rather than a thread ref. Threaded output strips quoted reply chains.`,
		Example: `  teamscli mail show mail:a1b2c3d4
  teamscli mail show mail:a1b2c3d4 --threaded
  teamscli mail show mail:a1b2c3d4 --html | pbcopy`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache := cacheFor(profile)
			ref, err := graph.ParseRef(args[0], cache)
			if err != nil {
				return err
			}
			if ref.Kind != graph.RefMail {
				return fmt.Errorf("mail show requires a mail:<id> ref; got %q", args[0])
			}

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			ctx := context.Background()
			out := c.OutOrStdout()

			if threaded {
				return runMailThread(ctx, client, out, ref.MailID, graph.ListThreadOptions{}, cache, asJSON, origID)
			}

			msg, err := graph.GetMessage(ctx, client, ref.MailID, rawHTML)
			if err != nil {
				return err
			}
			graph.UpsertMailIDs(cache, msg)

			if asJSON {
				j := graph.FormatMailMessageJSON(msg, true, false)
				enc := json.NewEncoder(out)
				enc.SetEscapeHTML(false)
				return enc.Encode(j)
			}

			// Fetch attachments when present.
			var attachments []graph.MailAttachment
			if msg.HasAttachments {
				attachments, _ = graph.ListAttachments(ctx, client, ref.MailID)
			}

			graph.FormatMailShow(out, msg, attachments, cache, origID)
			return nil
		},
	}

	cmd.Flags().BoolVar(&rawHTML, "html", false, "print raw HTML body instead of Markdown")
	cmd.Flags().BoolVar(&threaded, "threaded", false, "print the entire conversation, oldest first")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit JSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	return cmd
}

// ── thread ──────────────────────────────────────────────────────────────────

func newMailThreadCmd() *cobra.Command {
	var (
		limit   int
		cursor  string
		profile string
		asJSON  bool
		origID  bool
	)

	cmd := &cobra.Command{
		Use:   "thread <ref>",
		Short: "Print a full conversation thread, oldest first",
		Long: `Print every message in a conversation, oldest first. Accepts either a
thread ref ("thread:<8hex>") or any message ref ("mail:<8hex>") — in the
latter case the conversation is resolved from the message's conversationId.

Quoted reply chains are stripped from each message body so each reply
shows only the new content. To see full quoted bodies, use "mail show
<ref>" on individual messages.`,
		Example: `  teamscli mail thread thread:5c8e9f02
  teamscli mail thread mail:a1b2c3d4   # resolves the conversation from the message`,
		Args: cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache := cacheFor(profile)
			ref, err := graph.ParseRef(args[0], cache)
			if err != nil {
				return err
			}
			if ref.Kind != graph.RefMail && ref.Kind != graph.RefMailThread {
				return fmt.Errorf("mail thread requires a mail:<id> or thread:<id> ref; got %q", args[0])
			}

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			ctx := context.Background()
			out := c.OutOrStdout()

			var convID string
			if ref.Kind == graph.RefMailThread {
				convID = ref.ThreadID
			} else {
				// mail:<id> — fetch the message first to get its conversationId.
				msg, err := graph.GetMessage(ctx, client, ref.MailID, false)
				if err != nil {
					return err
				}
				graph.UpsertMailIDs(cache, msg)
				convID = msg.ConversationID
			}

			// Resolve cursor:XXXXXXXX → raw URL before use.
			resolvedCursor := cursor
			if cache != nil && strings.HasPrefix(cursor, "cursor:") {
				short := strings.TrimPrefix(cursor, "cursor:")
				if raw, err := cache.ResolveCursor(short); err == nil {
					resolvedCursor = raw
				}
			}

			opts := graph.ListThreadOptions{
				ConversationID: convID,
				Limit:          limit,
				Cursor:         resolvedCursor,
			}
			return runMailThread(ctx, client, out, "", opts, cache, asJSON, origID)
		},
	}

	cmd.Flags().IntVar(&limit, "limit", 50, "max messages per page")
	cmd.Flags().StringVar(&cursor, "cursor", "", "pagination cursor for very long threads")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	return cmd
}

// runMailThread is the shared implementation for "mail show --threaded" and
// "mail thread". When msgID is non-empty, it is a mail:<id> whose conversation
// is fetched first; otherwise opts.ConversationID is used directly.
func runMailThread(ctx context.Context, client *graph.Client, out io.Writer, msgID string, opts graph.ListThreadOptions, cache *idcache.Cache, asJSON bool, origID bool) error {
	if msgID != "" {
		msg, err := graph.GetMessage(ctx, client, msgID, false)
		if err != nil {
			return err
		}
		graph.UpsertMailIDs(cache, msg)
		opts.ConversationID = msg.ConversationID
	}

	msgs, nextLink, err := graph.ListThread(ctx, client, opts)
	if err != nil {
		return err
	}
	for _, m := range msgs {
		graph.UpsertMailIDs(cache, m)
	}

	// Store nextLink as a short opaque cursor before emitting.
	emitCursor := nextLink
	if cache != nil && nextLink != "" {
		if short := cache.StoreCursor(nextLink); short != "" {
			emitCursor = "cursor:" + short
		}
	}

	if asJSON {
		enc := json.NewEncoder(out)
		enc.SetEscapeHTML(false)
		for _, m := range msgs {
			j := graph.FormatMailMessageJSON(m, true, false)
			if err := enc.Encode(j); err != nil {
				return err
			}
		}
		return graph.WritePagination(out, emitCursor)
	}

	graph.FormatMailThread(out, msgs, emitCursor, cache, origID, opts.Limit)
	return nil
}

// ── search ──────────────────────────────────────────────────────────────────

func newMailSearchCmd() *cobra.Command {
	var (
		fromAddr string
		folder   string
		unread   bool
		limit    int
		profile  string
		asJSON   bool
		origID   bool
	)

	cmd := &cobra.Command{
		Use:   "search <keywords...>",
		Short: "Search the mailbox by keyword",
		Long: `Search the mailbox for messages matching keywords. Uses Graph $search,
which scans subject, body, sender, and recipients.`,
		Example: `  teamscli mail search "release approval"
  teamscli mail search invoice --from finance@contoso.com --unread
  teamscli mail search "PR-1234" --in "Sent Items"`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			query := joinArgs(args)
			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			opts := graph.SearchMessagesOptions{
				Query:    query,
				FromAddr: fromAddr,
				Folder:   folder,
				Unread:   unread,
				Limit:    limit,
			}
			msgs, err := graph.SearchMessages(context.Background(), client, opts)
			if err != nil {
				return err
			}

			cache := cacheFor(profile)
			for _, m := range msgs {
				graph.UpsertMailIDs(cache, m)
			}

			out := c.OutOrStdout()
			if asJSON {
				enc := json.NewEncoder(out)
				enc.SetEscapeHTML(false)
				for _, m := range msgs {
					j := graph.FormatMailMessageJSON(m, false, false)
					if err := enc.Encode(j); err != nil {
						return err
					}
				}
				return nil
			}

			graph.FormatMailSearch(out, msgs, query, cache, origID)
			return nil
		},
	}

	cmd.Flags().StringVar(&fromAddr, "from", "", "restrict to mail from this address (substring match)")
	cmd.Flags().StringVar(&folder, "in", "", "search within a specific folder (default: all folders)")
	cmd.Flags().BoolVar(&unread, "unread", false, "only unread messages")
	cmd.Flags().IntVar(&limit, "limit", 25, "max results")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	return cmd
}

// ── attachment (stub) ────────────────────────────────────────────────────────

func newMailAttachmentCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "attachment <ref>",
		Short: "Download a mail attachment (not yet implemented)",
		Long:  `Download a mail attachment. This command is not yet implemented.`,
		Args:  cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			return fmt.Errorf("mail attachment: not implemented yet — download support is deferred to a follow-up")
		},
	}
}

// ── move ─────────────────────────────────────────────────────────────────────

func newMailMoveCmd() *cobra.Command {
	var (
		to      string
		profile string
		origID  bool
		asJSON  bool
	)
	cmd := &cobra.Command{
		Use:   "move <ref>",
		Short: "Move a mail message to another folder",
		Long: `Move a message to a different Outlook folder.

The destination (--to) accepts well-known folder aliases, folder:<8hex> short IDs
from "teamscli mail folders" output, or a raw Graph folder ID:

  Well-known aliases: inbox, archive, deleted, junk, spam, drafts, sent
  Short IDs:          folder:<8hex>  (from "teamscli mail folders")
  Raw Graph ID:       AAMkAG...

Graph creates a new copy in the destination and removes the original, so the
returned ref replaces the old one — do not reuse the source ref after a move.`,
		Example: `  teamscli mail move mail:44646f82 --to archive`,
		Args:    cobra.ExactArgs(1),
		RunE: func(c *cobra.Command, args []string) error {
			if to == "" {
				return fmt.Errorf("--to is required; e.g. --to archive")
			}

			if profile == "" {
				profile, _ = keychain.ResolveDefault()
			}
			cache := cacheFor(profile)

			r, err := graph.ParseRef(args[0], cache)
			if err != nil {
				return fmt.Errorf("invalid ref %q: %w", args[0], err)
			}
			if r.Kind != graph.RefMail {
				return fmt.Errorf("ref must be a mail ref (mail:<id>); got kind %v", r.Kind)
			}
			resolvedTo, err := resolveMailFolder(to, cache)
			if err != nil {
				return err
			}
			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			moved, err := graph.MoveMessage(context.Background(), client, r.MailID, resolvedTo)
			if err != nil {
				return err
			}

			// Evict the stale entry — the old native ID is dead after a move.
			// Then write the new ID Graph assigned to the moved copy.
			if cache != nil {
				cache.DeleteByNativeIDSilent(r.MailID, idcache.KindMail)
			}
			graph.UpsertMailIDs(cache, moved)

			out := c.OutOrStdout()
			if asJSON {
				j := graph.FormatMailMessageJSON(moved, false, false)
				return graph.WriteMailJSON(out, j)
			}

			newRef := "mail:" + shortRef(moved.ID, origID)
			fmt.Fprintf(out, "moved\n→ teamscli mail show %s\n", newRef)
			return nil
		},
	}
	cmd.Flags().StringVar(&to, "to", "", "destination folder alias or raw folder ID (required)")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native IDs instead of short IDs in output hints")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit moved message as a JSON object")
	return cmd
}

// ── helpers ──────────────────────────────────────────────────────────────────

// joinArgs joins CLI args with spaces to form a search query string.
func joinArgs(args []string) string {
	result := ""
	for i, a := range args {
		if i > 0 {
			result += " "
		}
		result += a
	}
	return result
}

// resolveMailFolder turns a --in value into a Graph folder ID.
// Precedence: empty → "" (inbox default); well-known alias → canonical ID;
// folder:<8hex> or bare 8hex → cache lookup (KindFolder); else pass through
// as a raw Graph folder ID.
func resolveMailFolder(in string, cache *idcache.Cache) (string, error) {
	if in == "" {
		return "", nil
	}
	// Well-known alias (e.g. "archive", "sent", "Sent Items").
	if wk, ok := graph.WellKnownFolderID(strings.ToLower(in)); ok {
		return wk, nil
	}
	// folder:<8hex> or bare 8hex → cache lookup.
	bare := in
	if kind, b, ok := idcache.ParseKindedShortID(in); ok {
		if kind == idcache.KindFolder {
			bare = b
		} else {
			// A kinded ID with a different kind (e.g. mail:XXXXXXXX) — pass through.
			return in, nil
		}
	}
	if idcache.IsShortID(bare) {
		if cache == nil {
			// No cache available — treat as raw passthrough.
			return in, nil
		}
		entry, err := cache.Resolve(bare, idcache.KindFolder)
		if err != nil {
			return "", fmt.Errorf("unknown folder %q — run: teamscli mail folders", in)
		}
		return entry.NativeID, nil
	}
	// Raw Graph folder ID passthrough.
	return in, nil
}
