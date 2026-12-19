// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package cmd

import (
	"context"
	"errors"
	"fmt"
	"os"
	"scbake/internal/templateregistry"
	"scbake/internal/util"
	"scbake/pkg/lang"
	"scbake/pkg/templates"
	"sort"
	"strings"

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
	registryAddPins         []string
	pullSHA256              string
	pinRegistryName         string
	pinSHA256               string
)

// parsePins parses repeatable --pin template=sha256 flags into a map after
// validating each template name and digest.
func parsePins(values []string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	pins := make(map[string]string, len(values))
	for _, raw := range values {
		templateName, digest, ok := strings.Cut(raw, "=")
		if !ok || templateName == "" || digest == "" {
			return nil, fmt.Errorf("invalid --pin %q: expected <template>=<sha256>", util.Sanitize(raw))
		}
		if err := templateregistry.ValidateName(templateName); err != nil {
			return nil, fmt.Errorf("invalid --pin template name: %w", err)
		}
		if err := templateregistry.ValidatePin(digest); err != nil {
			return nil, fmt.Errorf("invalid --pin digest for template %q: %w", util.Sanitize(templateName), err)
		}
		if _, duplicate := pins[templateName]; duplicate {
			return nil, fmt.Errorf("duplicate --pin for template %q", util.Sanitize(templateName))
		}
		pins[templateName] = digest
	}
	return pins, nil
}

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
		pins, err := parsePins(registryAddPins)
		if err != nil {
			return err
		}
		m, err := templateregistry.NewManager()
		if err != nil {
			return err
		}
		if dryRun {
			if err := templateregistry.ValidateVersion(registryAddVersion); err != nil {
				return util.SanitizeError(fmt.Errorf("invalid registry version: %w", err))
			}
			if err := m.ValidateAddWithPins(args[0], registryAddSubdirectory, pins); err != nil {
				return util.SanitizeError(err)
			}
			msg := fmt.Sprintf("Would add registry %q (%s)", args[0], util.Sanitize(templateregistry.RedactURL(args[1])))
			if registryAddVersion != "" {
				msg += fmt.Sprintf(" [version: %s]", util.Sanitize(registryAddVersion))
			}
			if registryAddSubdirectory != "" {
				msg += fmt.Sprintf(" [subdir: %s]", util.Sanitize(registryAddSubdirectory))
			}
			if len(pins) > 0 {
				msg += fmt.Sprintf(" [pins: %d]", len(pins))
			}
			fmt.Println(msg)
			return nil
		}
		if err := m.AddWithPins(args[0], args[1], registryAddToken, registryAddVersion, registryAddSubdirectory, pins); err != nil {
			if !reportRegistryWarnings(err) {
				return err
			}
		}
		msg := fmt.Sprintf("Added registry %q (%s)", args[0], util.Sanitize(templateregistry.RedactURL(args[1])))
		if registryAddVersion != "" {
			msg += fmt.Sprintf(" [version: %s]", util.Sanitize(registryAddVersion))
		}
		if registryAddSubdirectory != "" {
			msg += fmt.Sprintf(" [subdir: %s]", util.Sanitize(registryAddSubdirectory))
		}
		if len(pins) > 0 {
			msg += fmt.Sprintf(" [pins: %d]", len(pins))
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
			if len(r.Pins) > 0 {
				names := make([]string, 0, len(r.Pins))
				for name := range r.Pins {
					names = append(names, util.Sanitize(name))
				}
				sort.Strings(names)
				extra += " [pinned: " + strings.Join(names, ",") + "]"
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
Every registry override requires a trusted SHA-256 pin for the extracted
template tree. Supply it once out of band with --sha256 (or preconfigure it with
'template registry add --pin template=<digest>' or 'template pin'); the pin is
persisted in registries.json and enforced on every later pull and resolution.
A pull downloads only when the cache is missing, invalid, or recorded for a
different version/source/pin; extracted content that does not match the pin is
rejected before caching or replacing trusted content. Supplying a digest that
differs from an existing pin fails; rotate explicitly with 'template pin'.
There is no --refresh flag; remove the cache to force a fetch.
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

		if pullSHA256 != "" {
			if err := templateregistry.ValidatePin(pullSHA256); err != nil {
				return fmt.Errorf("invalid --sha256 digest: %w", err)
			}
		}

		if dryRun {
			return planPullDryRun(m, templateName, pullSHA256)
		}

		return runTemplatePull(cmd.Context(), m, templateName, pullSHA256, pullRegistryName)
	},
}

type registryPullManager interface {
	PullContextWithDigest(ctx context.Context, registryName, templateName, suppliedDigest string) (bool, error)
	List() []templateregistry.Registry
}

// runTemplatePull shares the explicit-registry and all-registries pull paths.
// Committed durability/eviction warnings are reported without failing the
// command, and the fetched flag still drives the correct Pulled vs cached output.
func runTemplatePull(ctx context.Context, m registryPullManager, templateName, suppliedDigest, registryName string) error {
	if registryName != "" {
		fetched, err := m.PullContextWithDigest(ctx, registryName, templateName, suppliedDigest)
		if err != nil && !reportRegistryWarnings(err) {
			return fmt.Errorf("pulling template %q from registry %q: %w", templateName, registryName, util.SanitizeError(err))
		}
		printPullResult(templateName, registryName, fetched)
		return nil
	}
	registries := m.List()
	if len(registries) == 0 {
		return errors.New("no registries configured; use 'scbake template registry add' first")
	}
	var lastErr error
	for _, r := range registries {
		fetched, err := m.PullContextWithDigest(ctx, r.Name, templateName, suppliedDigest)
		if err != nil && !reportRegistryWarnings(err) {
			lastErr = err
			continue
		}
		printPullResult(templateName, r.Name, fetched)
		return nil
	}
	return fmt.Errorf("could not pull %q from any registry: %v", templateName, lastErr)
}

// planPullDryRun previews a pull without making a network request or writing
// the cache. With --registry it previews that registry; otherwise it reports
// the first configured registry whose plan is valid, matching the real scan's
// try-in-order behavior. Remote availability is unknown until a real pull.
func planPullDryRun(m *templateregistry.Manager, templateName, suppliedDigest string) error {
	if pullRegistryName != "" {
		plan, err := m.PlanPullWithDigest(pullRegistryName, templateName, suppliedDigest)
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
		plan, err := m.PlanPullWithDigest(r.Name, templateName, suppliedDigest)
		if err != nil {
			lastErr = err
			continue
		}
		printPullPlan(plan)
		return nil
	}
	return util.SanitizeError(fmt.Errorf("could not pull %q from any registry: %v", templateName, lastErr))
}

type registryPinManager interface {
	ValidatePin(registryName, templateName, digest string) error
	Pin(registryName, templateName, digest string) error
}

func runTemplatePin(m registryPinManager, registryName, templateName, digest string, dry bool) error {
	if err := templateregistry.ValidateName(templateName); err != nil {
		return fmt.Errorf("invalid template name: %w", err)
	}
	if registryName == "" {
		return errors.New("--registry is required")
	}
	if err := templateregistry.ValidateName(registryName); err != nil {
		return fmt.Errorf("invalid registry name: %w", err)
	}
	if err := templateregistry.ValidatePin(digest); err != nil {
		return fmt.Errorf("invalid --sha256 digest: %w", err)
	}
	if dry {
		if err := m.ValidatePin(registryName, templateName, digest); err != nil {
			return util.SanitizeError(err)
		}
		fmt.Printf("Would pin template %q in registry %q to sha256 %s\n", templateName, registryName, digest)
		return nil
	}
	if err := m.Pin(registryName, templateName, digest); err != nil {
		if !reportRegistryWarnings(err) {
			return util.SanitizeError(err)
		}
	}
	fmt.Printf("Pinned template %q in registry %q to sha256 %s\n", templateName, registryName, digest)
	return nil
}

var templatePinCmd = &cobra.Command{
	Use:   "pin <template>",
	Short: "Set or rotate a trusted template digest pin",
	Long: `Set or rotate the trusted SHA-256 tree digest for one template in a registry.
The digest is stored in registries.json and enforced before pull caches content
and on every template resolution. Use this explicit command to rotate a pin;
passing a different --sha256 to template pull refuses to change an existing pin.
With --dry-run, validation and a Would pin preview are printed without writing
registries.json or creating the config directory or lock file.`,
	Args: cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		m, err := templateregistry.NewManager()
		if err != nil {
			return err
		}
		return runTemplatePin(m, pinRegistryName, args[0], pinSHA256, dryRun)
	},
}

var templateDigestCmd = &cobra.Command{
	Use:   "digest <dir>",
	Short: "Compute the trusted SHA-256 digest of a template directory",
	Long: `Computes the deterministic SHA-256 digest scbake uses for template pins:
regular files under <dir>, sorted slash-normalized relative paths, with
length-framed path and content records. Run it on a trusted template directory
to obtain the value passed to template pull --sha256 or template pin --sha256.`,
	Args: cobra.ExactArgs(1),
	RunE: func(_ *cobra.Command, args []string) error {
		digest, err := templateregistry.HashTemplateTree(args[0])
		if err != nil {
			return util.SanitizeError(fmt.Errorf("hashing template directory: %w", err))
		}
		fmt.Println(digest)
		return nil
	},
}

func printPullPlan(plan templateregistry.PullPlan) {
	if plan.Cached {
		fmt.Printf("Would reuse cached template %q from registry %q (up to date)\n",
			plan.TemplateName, plan.RegistryName)
	} else {
		fmt.Printf("Would pull template %q from registry %q (%s)\n",
			plan.TemplateName, plan.RegistryName, util.Sanitize(plan.URL))
	}
	if plan.PinToInstall != "" {
		fmt.Printf("Would pin template %q in registry %q to sha256 %s (updates registries.json)\n",
			plan.TemplateName, plan.RegistryName, plan.PinToInstall)
	}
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
	registryAddCmd.Flags().StringArrayVar(&registryAddPins, "pin", nil, "Pinned template digest (<template>=<sha256>); repeatable")
	pullCmd.Flags().StringVar(&pullSHA256, "sha256", "", "Trusted SHA-256 template tree digest (required on first pull or to match an existing pin)")
	templatePinCmd.Flags().StringVar(&pinRegistryName, "registry", "", "Registry containing the template pin")
	templatePinCmd.Flags().StringVar(&pinSHA256, "sha256", "", "Trusted SHA-256 template tree digest")

	registryCmd.AddCommand(registryAddCmd)
	registryCmd.AddCommand(registryRemoveCmd)
	registryCmd.AddCommand(registryListCmd)
	templateCmd.AddCommand(registryCmd)
	templateCmd.AddCommand(pullCmd)
	templateCmd.AddCommand(templatePinCmd)
	templateCmd.AddCommand(templateDigestCmd)

	rootCmd.AddCommand(templateCmd)
}

// registryPolicy returns the local template cache directory, the configured
// registry names in insertion order, and the trusted per-template registry
// policies. The config is re-read on each call so a registry added or removed
// in the same process is observed immediately, and so the policy follows the
// running process's XDG directories.
//
// A config read error (malformed or unreadable registries.json) fails the run
// when a selected language pack or tooling template could resolve files from a
// registry, so an upgrade cannot silently render embedded templates instead of
// configured overrides. With --ignore-registry-config, or when the selection
// has no template files that a registry can override, the error warns to stderr
// and disables the registry tier instead. A missing config file is not an
// error; it simply means no registries are configured.
func registryPolicy(langName string, withTemplates []string) (
	cacheDir string, registries []string, policies []templateregistry.RegistryPolicy, err error,
) {
	m, err := templateregistry.NewManager()
	if err != nil {
		if ignoreRegistryConfig {
			fmt.Fprintf(os.Stderr,
				"⚠️  registry configuration unavailable: %v; --ignore-registry-config set; registry template overrides disabled\n", err)
			return "", nil, nil, nil
		}
		if !selectionCouldUseRegistry(langName, withTemplates) {
			fmt.Fprintf(os.Stderr,
				"⚠️  registry configuration unavailable: %v; registry template overrides disabled (selected templates do not use registry overrides)\n", err)
			return "", nil, nil, nil
		}
		return "", nil, nil, fmt.Errorf(
			"registry configuration unavailable: %w; registry template overrides disabled; pass --ignore-registry-config to continue without registry overrides",
			err,
		)
	}
	if ignoreRegistryConfig {
		fmt.Fprintln(os.Stderr, "⚠️  --ignore-registry-config set; registry template overrides disabled")
		return "", nil, nil, nil
	}
	list := m.List()
	names := make([]string, 0, len(list))
	for _, r := range list {
		names = append(names, r.Name)
	}
	return m.CacheDir(), names, templateregistry.PoliciesFromRegistries(list), nil
}

// selectionCouldUseRegistry reports whether any selected language pack or
// tooling template can resolve files through the registry tier. Handlers that
// scaffold without overridable template files cannot be registry-backed; a new
// handler defaults to true so a corrupt config fails closed until it is checked.
func selectionCouldUseRegistry(langName string, withTemplates []string) bool {
	if langName != "" {
		if _, err := lang.GetHandler(langName); err == nil {
			switch langName {
			case "svelte", "spring":
			default:
				return true
			}
		}
	}
	for _, name := range withTemplates {
		if _, err := templates.GetHandler(name); err != nil {
			continue
		}
		if name != "git" {
			return true
		}
	}
	return false
}
