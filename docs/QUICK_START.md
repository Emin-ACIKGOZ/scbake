# Quick Start: Get Started in 5 Minutes

## Install & Build

```bash
git clone https://github.com/Emin-ACIKGOZ/scbake.git
cd scbake
go build -o scbake main.go
```

## Create Your First Project

```bash
./scbake new my-backend --lang go --with makefile,ci_github
cd my-backend
```

What you get:
- ✅ Go project with `go.mod`
- ✅ `Makefile` with `build`, `test`, `lint` targets
- ✅ GitHub Actions CI configuration
- ✅ `scbake.toml` manifest tracking everything applied

## Explore

```bash
# See what was created
ls -la

# Check the manifest
cat scbake.toml

# List what's in your project
../scbake list projects

# See available templates
../scbake list templates
```

## Add More Templates

```bash
# Add a linter and dev container
../scbake apply --with go_linter,devcontainer

# Check the manifest (updated!)
cat scbake.toml
```

> **Pro Tip: Monorepos**
> `scbake` is natively monorepo-aware! You can add sub-projects to a central root:
> ```bash
> # From the root directory:
> ./scbake apply services/api --lang go
> ./scbake apply apps/web --lang svelte
> ```
> All projects will be tracked in the single `scbake.toml` at the root.

> **Non-Git monorepos:** root discovery is bounded by the nearest Git root by
> default, so a central manifest in a tree without `.git` needs
> `--allow-ancestor-search` when applying to a subproject. `update`, `drift`,
> `list`, `accept`, `unmanage`, and `recover` also need the flag; without it,
> `drift` finds no local manifest and fails instead of evaluating the central
> one. Run `scbake new <root-name> --with git` (or `git init`) to avoid it.

If something goes wrong:
```bash
# Undo the last operation
cd ..
rm -rf my-backend
# Or use --dry-run to preview first:
./scbake apply --dry-run --with go_linter
```

## Create Other Projects

### Java (Spring Boot) Backend

```bash
./scbake new my-api --lang spring --with makefile,ci_github,maven_linter
cd my-api
cat pom.xml  # Spring starter generated!
```

### Svelte Frontend

```bash
./scbake new my-frontend --lang svelte --with makefile,editorconfig
cd my-frontend
npm install  # Dependencies already configured
```

### Git-only Project

```bash
./scbake new my-docs --with git,editorconfig
cd my-docs
git log  # Already has initial commit!
```

Run this outside an existing Git work tree. The `git` template needs both a
configured author and committer identity (`user.name`/`user.email`, or both the
`GIT_AUTHOR_*` and `GIT_COMMITTER_*` pairs); when the template is not skipped, a
missing identity makes `new` fail before creating the project directory (a
`--dry-run` fails the same way). When the target already contains `.git`, has a
`.git` marker in its nearest existing ancestors, or is inside a work tree, the
template is skipped with a notice — no identity is needed and no nested
repository is created there. The ancestor check still applies when Git cannot
inspect the repository (`GIT_CEILING_DIRECTORIES`, an empty or corrupt `.git`,
or dubious ownership); bare repositories are not detected. Unset `GIT_DIR` and
`GIT_WORK_TREE` when using `--with git`: `GIT_DIR` alone can cause a skip, while
`GIT_DIR` with `GIT_WORK_TREE` naming another repository is not detected and
can commit into that repository.

## Available Languages

| Language | Use case | Requires |
|----------|----------|----------|
| **go** | Backend, CLI, services | `go` binary |
| **spring** | Java backends, services | `curl`, `unzip` |
| **svelte** | Frontends, web apps | `npm` |

**Note:** Spring scaffolding only requires `curl` and `unzip`. Java is required later to build the generated project, not to create it.

## Available Templates

| Template | Languages | What it does |
|----------|-----------|--|
| **git** | all | Initialize repo, first commit (skipped inside an existing work tree, below a `.git` marker, or when `.git` exists; when it actually initializes, requires a Git identity) |
| **editorconfig** | all | Standard editor formatting |
| **ci_github** | all | GitHub Actions workflows |
| **makefile** | all | Universal build scripts |
| **go_linter** | go | golangci-lint config |
| **maven_linter** | spring | Checkstyle for Spring/Java |
| **svelte_linter** | svelte | ESLint for Svelte (requires `npm`) |
| **community** | all | `CONTRIBUTING.md`, `CODE_OF_CONDUCT.md`, `SUPPORT.md`, and `GOVERNANCE.md` |
| **compliance** | all | `SECURITY.md`, `dependabot.yml`, `.github/CODEOWNERS`, and `LICENSE` from the embedded SPDX snapshot (requires `--license` and `--copyright-holder`) |
| **devcontainer** | all | VS Code dev container |

`scbake list templates` shows all 10 templates with each template's description,
supported languages, required binaries/flags, and `--set` keys; the same table
with priority bands is in the [README](../README.md#tooling-templates). A
language-specific template selected for a different project language fails
before any task runs; add `--force` to print a warning and apply it anyway.
Templates that declare neither supported-language metadata nor a compatibility
predicate (including simple custom handlers) are treated as compatible with
every language; a handler's compatibility predicate takes precedence over its
metadata.

## Dry-Run (Preview Without Changes)

Before applying changes, see what would happen:

```bash
./scbake apply --dry-run --with go_linter,devcontainer
# Shows what would be created, no actual changes
```

## Force Override

If scbake warns about overwrites:

```bash
./scbake apply --force --with go_linter
# Overrides existing files
```

`--force` also overrides the template language compatibility preflight: scbake
prints a warning naming the mismatch, then runs the selected template. Use it
only when you intentionally want a language-specific template in a different
project.

## Extend scbake

Want to add your own language or template? See [EXTENDING.md](./EXTENDING.md).

TL;DR:
1. Fork the repo
2. Add handler to `pkg/lang/mylag/` or `pkg/templates/mytemplate/`
3. Compile: `go build -o scbake main.go`
4. Use it: `scbake new test --lang mylag`

## Troubleshooting

**"command not found"**
- Ensure required binary is installed (go, npm, curl, etc.)
- Check: `which go`, `which npm`, etc.

**"File already exists"**
- Use `--dry-run` to preview first
- Use `--force` to overwrite

**"Transaction rollback"**
- If a task fails, scbake rolls back tracked project-file changes. Tool-managed dependency trees such as `node_modules` may be left partially updated; delete and reinstall from the lockfile if needed.
- Fix the issue and try again

## Next Steps

- **Read the README**: Full feature overview
- **Explore EXTENDING.md**: Add custom handlers
- **Check ARCHITECTURE.md**: Understand how scbake works
- **Report issues**: Found a bug? Open an issue on GitHub

---

**That's it!** You're now ready to scaffold projects with scbake.
