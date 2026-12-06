package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/Orestmega/flotilla/pkg/api"
	"github.com/Orestmega/flotilla/pkg/client"
)

func newApplyCommand(opts *rootOptions) *cobra.Command {
	var files []string
	cmd := &cobra.Command{
		Use:   "apply -f FILE|DIR",
		Short: "Create or update resources from manifests",
		Example: `  flotilla apply -f examples/web.yaml
  flotilla apply -f examples/
  cat app.yaml | flotilla apply -f -`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if len(files) == 0 {
				return fmt.Errorf("at least one -f is required")
			}
			objs, err := readManifests(files, cmd.InOrStdin())
			if err != nil {
				return err
			}
			c := opts.client()
			var failed []string
			for _, obj := range objs {
				result, err := applyObject(cmd, c, obj)
				ref := strings.ToLower(obj.GetKind()) + "/" + obj.GetObjectMeta().Name
				if err != nil {
					failed = append(failed, fmt.Sprintf("%s: %v", ref, err))
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s %s\n", ref, result)
			}
			if len(failed) > 0 {
				return fmt.Errorf("some resources could not be applied:\n  %s", strings.Join(failed, "\n  "))
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVarP(&files, "filename", "f", nil, "manifest file, directory or - for stdin")
	return cmd
}

func applyObject(cmd *cobra.Command, c *client.Client, obj api.Object) (string, error) {
	ri, _ := api.LookupResource(obj.GetKind())
	name := obj.GetObjectMeta().Name
	ctx := cmd.Context()

	existing := ri.New()
	err := c.Get(ctx, ri.Plural, name, existing)
	if client.IsNotFound(err) {
		return "created", c.Create(ctx, ri.Plural, obj, nil)
	}
	if err != nil {
		return "", err
	}
	obj.GetObjectMeta().ResourceVersion = 0 // last write wins for apply
	updated := ri.New()
	if err := c.Update(ctx, ri.Plural, name, obj, updated); err != nil {
		return "", err
	}
	if updated.GetObjectMeta().ResourceVersion == existing.GetObjectMeta().ResourceVersion {
		return "unchanged", nil
	}
	return "configured", nil
}

func newDeleteCommand(opts *rootOptions) *cobra.Command {
	var files []string
	var force bool
	cmd := &cobra.Command{
		Use:   "delete (-f FILE | RESOURCE NAME...)",
		Short: "Delete resources",
		Example: `  flotilla delete -f examples/web.yaml
  flotilla delete deployment web
  flotilla delete pod web-7f9c-abcde --force`,
		RunE: func(cmd *cobra.Command, args []string) error {
			c := opts.client()
			type target struct {
				ri   api.ResourceInfo
				name string
			}
			var targets []target
			if len(files) > 0 {
				objs, err := readManifests(files, cmd.InOrStdin())
				if err != nil {
					return err
				}
				for _, o := range objs {
					ri, _ := api.LookupResource(o.GetKind())
					targets = append(targets, target{ri, o.GetObjectMeta().Name})
				}
			} else {
				if len(args) == 0 {
					return fmt.Errorf("specify -f or RESOURCE NAME")
				}
				if len(args) == 1 {
					ri, name, err := parseTarget(args, "")
					if err != nil {
						return err
					}
					targets = append(targets, target{ri, name})
				} else {
					ri, ok := api.LookupResource(args[0])
					if !ok {
						return fmt.Errorf("unknown resource type %q", args[0])
					}
					for _, n := range args[1:] {
						targets = append(targets, target{ri, n})
					}
				}
			}
			var errs []string
			for _, t := range targets {
				ref := strings.ToLower(t.ri.Kind) + "/" + t.name
				if err := c.Delete(cmd.Context(), t.ri.Plural, t.name, force); err != nil {
					errs = append(errs, fmt.Sprintf("%s: %v", ref, err))
					continue
				}
				fmt.Fprintf(cmd.OutOrStdout(), "%s deleted\n", ref)
			}
			if len(errs) > 0 {
				return fmt.Errorf("%s", strings.Join(errs, "\n"))
			}
			return nil
		},
	}
	cmd.Flags().StringSliceVarP(&files, "filename", "f", nil, "manifest file, directory or - for stdin")
	cmd.Flags().BoolVar(&force, "force", false, "delete pods immediately without graceful termination")
	return cmd
}
