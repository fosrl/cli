package apicmd

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"

	"github.com/fosrl/cli/internal/openapi"
	"github.com/spf13/cobra"
)

type discoverOpts struct {
	connOpts
	Refresh bool
}

func addDiscoverFlags(cmd *cobra.Command, opts *discoverOpts) {
	cmd.Flags().StringVar(&opts.Endpoint, "endpoint", "", "Integration API URL, e.g. https://api.example.com (default: $"+envEndpoint+", the api_endpoint config key, or Pangolin Cloud)")
	cmd.Flags().BoolVar(&opts.Refresh, "refresh", false, "Download the API spec again instead of using the cached copy")
}

func loadSpec(cmd *cobra.Command, opts discoverOpts) (*openapi.Spec, string, error) {
	ctx := cmd.Context()
	endpoint, err := resolveEndpoint(ctx, opts.connOpts)
	if err != nil {
		return nil, "", err
	}
	// Warnings go to stderr so stdout stays parseable.
	warn := func(format string, args ...any) {
		fmt.Fprintf(cmd.ErrOrStderr(), "warning: "+format+"\n", args...)
	}
	spec, err := specLoader(endpoint, opts.Refresh, warn).Load(ctx)
	if err != nil {
		return nil, "", err
	}
	return spec, endpoint, nil
}

func endpointsCmd() *cobra.Command {
	opts := discoverOpts{}
	var tag string
	var deprecated bool

	cmd := &cobra.Command{
		Use:   "endpoints [terms...]",
		Short: "List integration API endpoints, optionally filtered",
		Long: `List the endpoints the server's integration API offers, read from the
OpenAPI spec it publishes (no API key needed).

Every term must match. A term starting with / matches endpoints whose path
it fits or starts with, so concrete IDs work (/site/12, /org/acme). Any other
term is matched, ignoring case, against the method, path, description and
tag. Deprecated endpoints are hidden unless --deprecated is given.`,
		Example: `  pangolin api endpoints
  pangolin api endpoints site
  pangolin api endpoints put resource
  pangolin api endpoints /site/12
  pangolin api endpoints --tag "Private Resource"`,
		RunE: func(cmd *cobra.Command, args []string) error {
			spec, endpoint, err := loadSpec(cmd, opts)
			if err != nil {
				return err
			}
			ops := spec.Search(openapi.SearchOptions{Terms: args, Tag: tag, Deprecated: deprecated})
			out := cmd.OutOrStdout()
			if len(ops) == 0 {
				fmt.Fprintf(out, "No endpoints on %s match.\n", endpoint)
				if tag != "" {
					fmt.Fprintf(out, "Tags: %s\n", strings.Join(tagNames(spec), ", "))
				}
				return nil
			}
			writeEndpointList(out, spec, ops)
			fmt.Fprintf(out, "\n%d endpoint(s) on %s. Details: pangolin api describe METHOD PATH\n", len(ops), endpoint)
			return nil
		},
	}

	addDiscoverFlags(cmd, &opts)
	cmd.Flags().StringVar(&tag, "tag", "", "Only list endpoints with this tag (e.g. Site, \"Public Resource\")")
	cmd.Flags().BoolVar(&deprecated, "deprecated", false, "Include deprecated endpoints")
	return cmd
}

func tagNames(spec *openapi.Spec) []string {
	names := make([]string, 0, len(spec.Tags))
	for _, t := range spec.Tags {
		names = append(names, t.Name)
	}
	return names
}

// writeEndpointList prints ops grouped by tag, in the spec's tag order.
func writeEndpointList(w io.Writer, spec *openapi.Spec, ops []*openapi.Operation) {
	groups := map[string][]*openapi.Operation{}
	var order []string
	for _, t := range spec.Tags {
		order = append(order, t.Name)
	}
	for _, op := range ops {
		tag := op.Tag()
		if _, ok := groups[tag]; !ok {
			known := false
			for _, t := range order {
				if t == tag {
					known = true
					break
				}
			}
			if !known {
				order = append(order, tag)
			}
		}
		groups[tag] = append(groups[tag], op)
	}

	first := true
	for _, tag := range order {
		list := groups[tag]
		if len(list) == 0 {
			continue
		}
		if !first {
			fmt.Fprintln(w)
		}
		first = false
		fmt.Fprintf(w, "%s\n", tag)
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		for _, op := range list {
			desc := op.Short()
			if op.Deprecated {
				desc = "(deprecated) " + desc
			}
			fmt.Fprintf(tw, "  %s\t%s\t%s\n", op.Method, op.Path, truncate(desc, 100))
		}
		tw.Flush()
	}
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.TrimSpace(s[:n-3]) + "..."
}

func describeCmd() *cobra.Command {
	opts := discoverOpts{}
	var asJSON bool

	cmd := &cobra.Command{
		Use:   "describe [METHOD] <path>",
		Short: "Show an endpoint's parameters, body fields and response",
		Long: `Show what an integration API endpoint takes and returns, read from the
OpenAPI spec the server publishes (no API key needed).

<path> may be the template from ` + "`pangolin api endpoints`" + ` (/site/{siteId})
or a concrete path (/site/12). Without METHOD, every method on the path is
described.`,
		Example: `  pangolin api describe PUT /org/{orgId}/site
  pangolin api describe /site/12
  pangolin api describe post /resource/5 --json`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			method, path := "", args[0]
			if len(args) == 2 {
				method, path = strings.ToUpper(args[0]), args[1]
			}

			spec, endpoint, err := loadSpec(cmd, opts)
			if err != nil {
				return err
			}

			ops, err := describeTargets(spec, method, path)
			if err != nil {
				return fmt.Errorf("%w (on %s)", err, endpoint)
			}

			out := cmd.OutOrStdout()
			if asJSON {
				type entry struct {
					Method    string          `json:"method"`
					Path      string          `json:"path"`
					Operation json.RawMessage `json:"operation"`
				}
				list := make([]entry, len(ops))
				for i, op := range ops {
					list[i] = entry{op.Method, op.Path, op.Raw}
				}
				enc := json.NewEncoder(out)
				enc.SetIndent("", "  ")
				if len(list) == 1 {
					return enc.Encode(list[0])
				}
				return enc.Encode(list)
			}
			for i, op := range ops {
				if i > 0 {
					fmt.Fprintln(out, "\n---")
					fmt.Fprintln(out)
				}
				openapi.RenderOperation(out, op)
			}
			return nil
		},
	}

	addDiscoverFlags(cmd, &opts)
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the operation as JSON instead of text")
	return cmd
}

func describeTargets(spec *openapi.Spec, method, path string) ([]*openapi.Operation, error) {
	norm := openapi.NormalizePath(path)
	if method != "" {
		op, template := spec.Resolve(method, norm)
		switch {
		case op != nil:
			return []*openapi.Operation{op}, nil
		case template != "":
			return nil, fmt.Errorf("%s takes %s, not %s", template, strings.Join(spec.MethodsFor(template), ", "), method)
		default:
			return nil, fmt.Errorf("no endpoint matches %s; search with `pangolin api endpoints <word>`", norm)
		}
	}

	matches := spec.MatchPaths(norm)
	if len(matches) == 0 {
		return nil, fmt.Errorf("no endpoint matches %s; search with `pangolin api endpoints <word>`", norm)
	}
	var ops []*openapi.Operation
	for _, m := range openapi.Methods {
		if op := spec.Find(m, matches[0]); op != nil {
			ops = append(ops, op)
		}
	}
	return ops, nil
}
