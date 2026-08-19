package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"io"

	"github.com/cgrossde/teamscli/internal/graph"
	"github.com/cgrossde/teamscli/internal/idcache"
	"github.com/cgrossde/teamscli/internal/keychain"
	"github.com/spf13/cobra"
)

// newMailFoldersCmd returns the "mail folders" subcommand.
func newMailFoldersCmd() *cobra.Command {
	var (
		hidden    bool
		asJSON    bool
		origID    bool
		profile   string
		parent    string
		recursive bool
	)

	cmd := &cobra.Command{
		Use:   "folders",
		Short: "List Outlook mail folders",
		Long: `List all top-level Outlook mail folders with message counts and subfolder counts.

Use --parent <folder> to list the immediate children of one folder (accepts a
well-known alias, folder:<shortID>, or a raw Graph folder ID).

Use --recursive to walk the entire folder tree and render it as an indented
tree with message counts per node.

--parent and --recursive are mutually exclusive. Use --hidden to include
hidden system folders.`,
		Example: `  teamscli mail folders`,
		RunE: func(c *cobra.Command, args []string) error {
			var err error
			if profile == "" {
				profile, err = keychain.ResolveDefault()
				if err != nil {
					return fmt.Errorf("no profile — run: teamscli auth login")
				}
			}

			cache := cacheFor(profile)

			client, err := graph.NewClient(profile)
			if err != nil {
				return fmt.Errorf("auth: %w; run: teamscli auth login", err)
			}

			out := c.OutOrStdout()

			switch {
			case recursive:
				nodes, err := graph.WalkFolders(context.Background(), client, hidden)
				if err != nil {
					return err
				}
				for _, n := range nodes {
					f := n.Folder
					if cache != nil {
						cache.UpsertSilent(idcache.Entry{
							ShortID:  idcache.ShortID(f.ID),
							Kind:     idcache.KindFolder,
							NativeID: f.ID,
							Display:  f.DisplayName,
						})
					}
				}
				if asJSON {
					return mailFoldersTreeJSON(out, nodes, origID)
				}
				graph.FormatMailFolderTree(out, nodes, cache, origID)

			case parent != "":
				parentID, err := resolveMailFolder(parent, cache)
				if err != nil {
					return err
				}
				folders, err := graph.ListChildFolders(context.Background(), client, parentID, hidden)
				if err != nil {
					return err
				}
				for _, f := range folders {
					if cache != nil {
						cache.UpsertSilent(idcache.Entry{
							ShortID:  idcache.ShortID(f.ID),
							Kind:     idcache.KindFolder,
							NativeID: f.ID,
							Display:  f.DisplayName,
						})
					}
				}
				if asJSON {
					return mailFoldersJSON(out, folders, origID)
				}
				graph.FormatMailFolders(out, folders, cache, origID, parent)

			default:
				folders, err := graph.ListFolders(context.Background(), client, hidden)
				if err != nil {
					return err
				}
				for _, f := range folders {
					if cache != nil {
						cache.UpsertSilent(idcache.Entry{
							ShortID:  idcache.ShortID(f.ID),
							Kind:     idcache.KindFolder,
							NativeID: f.ID,
							Display:  f.DisplayName,
						})
					}
				}
				if asJSON {
					return mailFoldersJSON(out, folders, origID)
				}
				graph.FormatMailFolders(out, folders, cache, origID, "")
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&hidden, "hidden", false, "include hidden folders")
	cmd.Flags().BoolVar(&asJSON, "json", false, "emit NDJSON")
	cmd.Flags().BoolVar(&origID, "orig-id", false, "use native folder IDs instead of short IDs in output hints")
	cmd.Flags().StringVar(&profile, "profile", "", "credential profile")
	cmd.Flags().StringVar(&parent, "parent", "", "list child folders of this folder (well-known alias, folder:<id>, or raw Graph folder ID)")
	cmd.Flags().BoolVar(&recursive, "recursive", false, "list the full folder tree as an indented tree")
	cmd.MarkFlagsMutuallyExclusive("parent", "recursive")
	return cmd
}

// mailFolderJSON is the JSON-serialisable shape for one mail folder.
type mailFolderJSON struct {
	ID               string `json:"id"`
	ShortID          string `json:"short_id"`
	Ref              string `json:"ref"`
	DisplayName      string `json:"displayName"`
	TotalItemCount   int    `json:"totalItemCount"`
	UnreadItemCount  int    `json:"unreadItemCount"`
	ChildFolderCount int    `json:"childFolderCount"`
	Depth            int    `json:"depth,omitempty"`
}

// mailFoldersJSON writes one NDJSON line per folder.
func mailFoldersJSON(w io.Writer, folders []graph.MailFolder, origID bool) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, f := range folders {
		shortID := idcache.KindedShortID(idcache.KindFolder, f.ID)
		ref := "folder:" + idcache.ShortID(f.ID)
		if origID {
			ref = "folder:" + f.ID
		}
		j := mailFolderJSON{
			ID:               f.ID,
			ShortID:          shortID,
			Ref:              ref,
			DisplayName:      f.DisplayName,
			TotalItemCount:   f.TotalItemCount,
			UnreadItemCount:  f.UnreadItemCount,
			ChildFolderCount: f.ChildFolderCount,
		}
		if err := enc.Encode(j); err != nil {
			return fmt.Errorf("encode folder JSON: %w", err)
		}
	}
	return nil
}

// mailFoldersTreeJSON writes one NDJSON line per FolderNode, including depth.
func mailFoldersTreeJSON(w io.Writer, nodes []graph.FolderNode, origID bool) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, n := range nodes {
		f := n.Folder
		shortID := idcache.KindedShortID(idcache.KindFolder, f.ID)
		ref := "folder:" + idcache.ShortID(f.ID)
		if origID {
			ref = "folder:" + f.ID
		}
		j := mailFolderJSON{
			ID:               f.ID,
			ShortID:          shortID,
			Ref:              ref,
			DisplayName:      f.DisplayName,
			TotalItemCount:   f.TotalItemCount,
			UnreadItemCount:  f.UnreadItemCount,
			ChildFolderCount: f.ChildFolderCount,
			Depth:            n.Depth,
		}
		if err := enc.Encode(j); err != nil {
			return fmt.Errorf("encode folder JSON: %w", err)
		}
	}
	return nil
}
