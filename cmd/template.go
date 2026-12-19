// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"errors"
	"fmt"
	"os"
	"scbake/internal/templateregistry"
	"scbake/internal/util"
	"scbake/pkg/lang"
	"scbake/pkg/templates"

	"github.com/spf13/cobra"
)

// templateCmd represents the 'scbake template' command tree.
var templateCmd = &cobra.Command{
	Use:   "template",
	Short: "Manage template registries and remote templates",
	Long: `Manage remote template registries and pull templates.
Registries are named sources of template overrides that supplement
the embedded templates and --template-dir overrides.`,
	RunE: helpOnNoArgs,
}

var registryCmd = &cobra.Command{
	Use:   "registry",
	Short: "Manage template registries",
	Long: `Manage template registries.
With --dry-run, add and remove validate the same input, duplicate/missing
registry, and config-path safety and writability conditions as the real command
(remove also checks cache-eviction staging), without writing registries.json or
touching the cache.`,
	RunE: helpOnNoArgs,
}

var (
	registryAddToken        string
	registryAddVersion      string
	registryAddSubdirectory string
)

var registryAddCmd = &cobra.Command{
	Use:   "add <name> <url>",
	Short: "Add a template registry",
	Long: `Add a named template registry with optional authentication token,
default version, and subdirectory for template extraction.

Token can also be provided via SCBAKE_REGISTRY_TOKEN_<NAME> env var at pull time.
The --token flag stores the token in the config file; use the env var to avoid that.`,
	Args: cobra.ExactArgs(2), //nolint:mnd // 2 is the expected arg count for name+url
	RunE: func(_ *cobra.Command, args []string) error {
		if err := templateregistry.ValidateName(args[0]); err != nil {
			return fmt.Errorf("invalid registry name: %w", err)
		}
		m, err := templateregistry.NewManager()
		if err != nil {
			return err
		}
		if dryRun {
			if err := templateregistry.ValidateVersion(registryAddVersion); err != nil {
				return util.SanitizeError(fmt.Errorf("invalid registry version: %w", err))
			}
			if err := m.ValidateAdd(args[0], registryAddSubdirectory); err != nil {
				return util.SanitizeError(err)
			}
			msg := fmt.Sprintf("Would add registry %q (%s)", args[0], util.Sanitize(templateregistry.RedactURL(args[1])))
			if registryAddVersion != "" {
				msg += fmt.Sprintf(" [version: %s]", util.Sanitize(registryAddVersion))
			}
			if registryAddSubdirectory != "" {
				msg += fmt.Sprintf(" [subdir: %s]", util.Sanitize(registryAddSubdirectory))
			}
			fmt.Println(msg)
			return nil
		}
		if err := m.Add(args[0], args[1], registryAddToken, registryAddVersion, registryAddSubdirectory); err != nil {
			if !reportRegistryWarnings(err) {
				return err
			}
		}
		msg := fmt.Sprintf("Added registry %q (%s)", args[0], templateregistry.RedactURL(args[1]))
		if registryAddVersion != "" {
			msg += fmt.Sprintf(" [version: %s]", util.Sanitize(registryAddVersion))
		}
		if registryAddSubdirectory != "" {
			msg += fmt.Sprintf(" [subdir: %s]", util.Sanitize(registryAddSubdirectory))
		}
		fmt.Println(msg)
		return nil
	},
}

var registryRemoveCmd = &cobra.Command{
	Use:   "remove <name>",
	Short: "Remove a template registry",
	Args:  cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		m, err := templateregistry.NewManager()
		if err != nil {
			return err
		}
		if dryRun {
			if err := m.ValidateRemove(args[0]); err != nil {
				return util.SanitizeError(err)
			}
			fmt.Printf("Would remove registry %q\n", args[0])
			return nil
		}
		if err := m.Remove(args[0]); err != nil {
			// DurabilityWarning and EvictionWarning mean the config change is
			// already committed; report them as warnings and keep success exit.
			if !reportRegistryWarnings(err) {
				return err
			}
		}
		fmt.Printf("Removed registry %q\n", args[0])
		return nil
	},
}

// reportRegistryWarnings prints committed-mutation warnings and reports whether
// err consists solely of those warnings (including joined or wrapped warnings).
// Any non-warning error component makes it return false so callers propagate an
// ordinary failure instead of treating it as success.
func reportRegistryWarnings(err error) bool {
	warnings, allWarnings := collectRegistryWarnings(err)
	for _, warning := range warnings {
		fmt.Fprintf(os.Stderr, "Warning: %v\n", warning)
	}
	return allWarnings
}

// collectRegistryWarnings recursively classifies err into recognized
// committed-mutation warnings. Warning values are terminal leaves and are not
// unwrapped into their underlying filesystem errors.
func collectRegistryWarnings(err error) (warnings []error, allWarnings bool) {
	if err == nil {
		return nil, false
	}
	switch warning := err.(type) {
	case *templateregistry.DurabilityWarning:
		return []error{warning}, true
	case *templateregistry.EvictionWarning:
		return []error{warning}, true
	}
	if multi, ok := err.(interface{ Unwrap() []error }); ok {
		children := multi.Unwrap()
		if len(children) == 0 {
			return nil, false
		}
		allWarnings = true
		for _, child := range children {
			childWarnings, childOK := collectRegistryWarnings(child)
			warnings = append(warnings, childWarnings...)
			if !childOK {
				allWarnings = false
			}
		}
		return warnings, allWarnings
	}
	if single, ok := err.(interface{ Unwrap() error }); ok {
		return collectRegistryWarnings(single.Unwrap())
	}
	return nil, false
}

var registryListCmd = &cobra.Command{
	Use:   "list",
	Short: "List all template registries",
	Args:  cobra.NoArgs,
	RunE: func(_ *cobra.Command, _ []string) error {
		m, err := templateregistry.NewManager()
		if err != nil {
			return err
		}
		registries := m.List()
		if len(registries) == 0 {
			fmt.Println("No registries configured.")
			return nil
		}
		fmt.Println("Template Registries:")
		for _, r := range registries {
			extra := ""
			if r.Version != "" {
				extra += " version=" + util.Sanitize(r.Version)
			}
			if r.Subdirectory != "" {
				extra += " subdir=" + util.Sanitize(r.Subdirectory)
			}
			if r.Token != "" {
				extra += " [token set]"
			}
			fmt.Printf("  %s (%s)%s\n", util.Sanitize(r.Name), templateregistry.RedactURL(r.URL), extra)
		}
		return nil
	},
}

var pullCmd = &cobra.Command{
	Use:   "pull <name> [--registry <registry>]",
	Short: "Pull a template from a registry",
	Long: `Downloads a template archive from a registry and caches it locally.
Only built-in tooling templates and language packs can be pulled: a registry
overrides files belonging to a name scbake already knows and cannot add new
names. Use 'scbake list templates' or 'scbake list langs' to see valid names.
Use --registry to specify which registry to pull from.
A pull makes a network request only when the cached copy is missing, invalid,
or recorded for a different version or source URL; when a valid cached copy
exists it is reported as up to date and no request is made. There is no --refresh flag; remove the cache to force a fetch.
With --dry-run, no request is made and no cache entry is written; the command
reports the template and redacted archive URL it would fetch, or that a cached
copy is up to date. Remote availability is not checked.
Authentication uses the stored token or the SCBAKE_REGISTRY_TOKEN_<NAME> env var.
Pulled files are used as overrides by handlers that read template files; the
git, svelte, and spring handlers currently scaffold without overridable
templates.`,
	Args: cobra.ExactArgs(1),
	RunE: func(cmd *cobra.Command, args []string) error {
		templateName := args[0]
		if err := templateregistry.ValidateName(templateName); err != nil {
			return fmt.Errorf("invalid template name: %w", err)
		}
		if _, err := templates.GetHandler(templateName); err != nil {
			if _, langErr := lang.GetHandler(templateName); langErr != nil {
				return fmt.Errorf(
					"cannot pull %q: registries only override built-in templates and language packs, they cannot add new names",
					templateName,
				)
			}
		}
		if pullRegistryName != "" {
			if err := templateregistry.ValidateName(pullRegistryName); err != nil {
				return fmt.Errorf("invalid registry name: %w", err)
			}
		}

		m, err := templateregistry.NewManager()
		if err != nil {
			return err
		}

		if dryRun {
			return planPullDryRun(m, templateName)
		}

		if pullRegistryName != "" {
			fetched, err := m.PullContext(cmd.Context(), pullRegistryName, templateName)
			if err != nil {
				return fmt.Errorf("pulling template %q from registry %q: %w", templateName, pullRegistryName, err)
			}
			printPullResult(templateName, pullRegistryName, fetched)
		} else {
			registries := m.List()
			if len(registries) == 0 {
				return errors.New("no registries configured; use 'scbake template registry add' first")
			}
			var lastErr error
			for _, r := range registries {
				fetched, err := m.PullContext(cmd.Context(), r.Name, templateName)
				if err != nil {
					lastErr = err
					continue
				}
				printPullResult(templateName, r.Name, fetched)
				return nil
			}
			return fmt.Errorf("could not pull %q from any registry: %v", templateName, lastErr)
		}

		return nil
	},
}

// planPullDryRun previews a pull without making a network request or writing
// the cache. With --registry it previews that registry; otherwise it reports
// the first configured registry whose plan is valid, matching the real scan's
// try-in-order behavior. Remote availability is unknown until a real pull.
func planPullDryRun(m *templateregistry.Manager, templateName string) error {
	if pullRegistryName != "" {
		plan, err := m.PlanPull(pullRegistryName, templateName)
		if err != nil {
			return util.SanitizeError(fmt.Errorf("pulling template %q from registry %q: %w", templateName, pullRegistryName, err))
		}
		printPullPlan(plan)
		return nil
	}

	registries := m.List()
	if len(registries) == 0 {
		return errors.New("no registries configured; use 'scbake template registry add' first")
	}
	var lastErr error
	for _, r := range registries {
		plan, err := m.PlanPull(r.Name, templateName)
		if err != nil {
			lastErr = err
			continue
		}
		printPullPlan(plan)
		return nil
	}
	return util.SanitizeError(fmt.Errorf("could not pull %q from any registry: %v", templateName, lastErr))
}

func printPullPlan(plan templateregistry.PullPlan) {
	if plan.Cached {
		fmt.Printf("Would reuse cached template %q from registry %q (up to date)\n",
			plan.TemplateName, plan.RegistryName)
		return
	}
	fmt.Printf("Would pull template %q from registry %q (%s)\n",
		plan.TemplateName, plan.RegistryName, util.Sanitize(plan.URL))
}

// printPullResult reports whether the template was downloaded or served from a
// valid cache entry, which makes no network request.
func printPullResult(templateName, registryName string, fetched bool) {
	if fetched {
		fmt.Printf("Pulled template %q from registry %q\n", templateName, registryName)
		return
	}
	fmt.Printf("Template %q from registry %q is up to date (cached)\n", templateName, registryName)
}

var pullRegistryName string

func init() {
	pullCmd.Flags().StringVarP(&pullRegistryName, "registry", "r", "", "Registry to pull from")
	registryAddCmd.Flags().StringVar(&registryAddToken, "token", "", "Authentication token for the registry")
	registryAddCmd.Flags().StringVar(&registryAddVersion, "version", "", "Default template version")
	registryAddCmd.Flags().StringVar(&registryAddSubdirectory, "subdirectory", "", "Subdirectory within template archives")

	registryCmd.AddCommand(registryAddCmd)
	registryCmd.AddCommand(registryRemoveCmd)
	registryCmd.AddCommand(registryListCmd)
	templateCmd.AddCommand(registryCmd)
	templateCmd.AddCommand(pullCmd)

	rootCmd.AddCommand(templateCmd)
}

// registryPolicy returns the local template cache directory and the configured
// registry names in insertion order. The config is re-read on each call so a
// registry added or removed in the same process is observed immediately, and so
// the policy follows the running process's XDG directories.
//
// A config read error (malformed or unreadable registries.json) is warned to
// stderr and yields an empty policy: the registry tier is disabled and
// templates fall back to --template-dir or the embedded defaults. A missing
// config file is not an error; it simply means no registries are configured.
func registryPolicy() (cacheDir string, registries []string) {
	m, err := templateregistry.NewManager()
	if err != nil {
		fmt.Fprintf(os.Stderr, "⚠️  registry configuration unavailable: %v; registry template overrides disabled\n", err)
		return "", nil
	}
	list := m.List()
	names := make([]string, 0, len(list))
	for _, r := range list {
		names = append(names, r.Name)
	}
	return m.CacheDir(), names
}
