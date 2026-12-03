package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/VinnsEdesigner/vyzorix-cli/internal/config"
	deploycli "github.com/VinnsEdesigner/vyzorix-cli/internal/deploy"
	"github.com/VinnsEdesigner/vyzorix-cli/internal/ui"
)

// Exit codes. Zero is success; a refusal from the server is 1, with the server's
// reason printed verbatim; a local failure (bad flags, unreadable file, an
// unreachable server) is 2, so a caller can tell "the server said no" from "the
// command never reached the server".
const (
	exitOK      = 0
	exitRefused = 1
	exitUsage   = 2
)

// version is the released build's version, injected at build time with
// -ldflags "-X main.version=v0.1.0". A build from a working tree reports "dev",
// so an unreleased binary cannot be mistaken for a tagged one.
var version = "dev"

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr))
}

func run(args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		usage(stderr)

		return exitUsage
	}

	ctx := context.Background()

	switch args[0] {
	case "login":
		return runLogin(ctx, args[1:], stdout, stderr)
	case "logout":
		return runLogout(stdout, stderr)
	case "whoami":
		return runWhoami(ctx, args[1:], stdout, stderr)
	case "deploy":
		return runDeploy(ctx, args[1:], stdout, stderr)
	case "build":
		return runBuild(ctx, args[1:], stdout, stderr)
	case "secrets":
		return runSecrets(ctx, args[1:], stdout, stderr)
	case "docker":
		return runDocker(ctx, args[1:], stdout, stderr)
	case "shell":
		return runShell(ctx, args[1:], stdout, stderr)
	case "instance-role":
		return runInstanceRole(ctx, args[1:], stdout, stderr)
	case "instance-admins":
		return runInstanceAdmins(ctx, args[1:], stdout, stderr)
	case "-v", "--version", "version":
		_, _ = fmt.Fprintf(stdout, "vyzorix %s\n", version)

		return exitOK
	case "-h", "--help", "help":
		usage(stdout)

		return exitOK
	default:
		ui.New(stderr).Error("unknown command %q", args[0])
		_, _ = fmt.Fprintln(stderr)
		usage(stderr)

		return exitUsage
	}
}

func runLogin(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("login", flag.ContinueOnError)
	fs.SetOutput(stderr)

	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")
	device := fs.String("device", "", "optional device id, to show its tier")
	apiKey := fs.String("api-key", "", "user API key (or VYZORIX_API_KEY)")
	credential := fs.String("deploy-credential", "", "device-scoped CI token (or VYZORIX_DEPLOY_CREDENTIAL)")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	saved, err := config.Load()
	if err != nil {
		ui.New(stderr).Error("could not read config: %v", err)

		return exitUsage
	}

	base := resolve(*server, "VYZORIX_SERVER", saved.Server)
	if base == "" {
		ui.New(stderr).Error("--server or VYZORIX_SERVER is required")

		return exitUsage
	}

	auth := deploycli.Auth{
		APIKey:           resolve(*apiKey, "VYZORIX_API_KEY", ""),
		DeployCredential: resolve(*credential, "VYZORIX_DEPLOY_CREDENTIAL", ""),
	}
	if !auth.Valid() {
		ui.New(stderr).Error("provide exactly one of --api-key or --deploy-credential")

		return exitUsage
	}

	orgID := resolve(*org, "VYZORIX_ORG", "")

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	printer.Step("Signing in to %s", base)

	identity, err := client.Whoami(ctx, *device)
	if err != nil {
		return reportError(err, stderr)
	}

	// An API key carries no org, so the server's answer is the org to save. A
	// deploy credential already carried one.
	if orgID == "" {
		orgID = identity.OrgID
	}

	printer.Success("Signed in")
	printer.Blank()
	deploycli.PrintIdentity(printer, identity)

	if err := config.Save(&config.File{
		Server:     base,
		Org:        orgID,
		APIKey:     auth.APIKey,
		Credential: auth.DeployCredential,
	}); err != nil {
		ui.New(stderr).Error("could not save config: %v", err)

		return exitUsage
	}

	if path, err := config.Path(); err == nil {
		printer.Blank()
		printer.Detail("Saved to %s", path)
	}

	return exitOK
}

func runLogout(stdout, stderr *os.File) int {
	if err := config.Remove(); err != nil {
		ui.New(stderr).Error("could not remove config: %v", err)

		return exitUsage
	}

	ui.New(stdout).Success("Signed out")

	return exitOK
}

func runWhoami(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("whoami", flag.ContinueOnError)
	fs.SetOutput(stderr)

	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")
	device := fs.String("device", "", "optional device id, to show its tier")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	if err := requireAuth(base, orgID, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	identity, err := client.Whoami(ctx, *device)
	if err != nil {
		return reportError(err, stderr)
	}

	deploycli.PrintIdentity(printer, identity)

	return exitOK
}

// runDeploy implements `vyzorix deploy --org ORG --device DEV [--file vyzorix.toml]`.
func runDeploy(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("deploy", flag.ContinueOnError)
	fs.SetOutput(stderr)

	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")
	device := fs.String("device", "", "target device id (required)")
	file := fs.String("file", "vyzorix.toml", "path to the manifest")
	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	dryRun := fs.Bool("dry-run", false, "compile and authorise, but do not deliver")
	build := fs.Bool("build", false, "run `vyzorix build` first, then deploy the result")
	recipe := fs.String("recipe", "vyzorix.build.toml", "path to the build recipe (with --build)")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	// `--build` builds first, then deploys what it wrote. The two commands' --file
	// flags mean different files, so the build's arguments are composed explicitly:
	// the recipe in, the deploy's manifest out.
	if *build {
		buildArgs := []string{"--device", *device, "--file", *recipe, "--manifest-out", *file}

		if *server != "" {
			buildArgs = append(buildArgs, "--server", *server)
		}

		if *org != "" {
			buildArgs = append(buildArgs, "--org", *org)
		}

		if code := runBuild(ctx, buildArgs, stdout, stderr); code != exitOK {
			return code
		}
	}

	if err := requireDeploy(base, orgID, *device, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	manifest, err := os.ReadFile(*file)
	if err != nil {
		ui.New(stderr).Error("could not read %s: %v", *file, err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	printer.Step("Deploying to %s", *device)

	result, err := client.Deploy(ctx, manifest, deploycli.DeployOptions{
		Org:    orgID,
		Device: *device,
		DryRun: *dryRun,
	}, printer)
	if err != nil {
		return reportError(err, stderr)
	}

	deploycli.PrintReport(printer, result)

	return exitOK
}

// runBuild implements `vyzorix build --device DEV [--file vyzorix.build.toml]`.
func runBuild(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	fs.SetOutput(stderr)

	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")
	device := fs.String("device", "", "target device id (needed unless the recipe sets abi)")
	file := fs.String("file", "vyzorix.build.toml", "path to the build recipe")
	out := fs.String("manifest-out", "vyzorix.toml", "where to write the rendered manifest")
	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	version := fs.String("version", "", "artifact version (or the recipe's build.version)")
	projectDir := fs.String("project-dir", ".", "the project root the recipe's paths are relative to")
	publish := fs.String("publish", "ghcr", "publish backend (ghcr | object | composite)")
	deviceBackend := fs.String("device-backend", "object", "composite: where the device fetches (object)")
	recordBackend := fs.String("record-backend", "ghcr", "composite: where the build is recorded (ghcr)")
	timeout := fs.Int("timeout", 0, "build timeout in seconds (0 = the builder's default)")
	memory := fs.String("memory", "", "build memory cap, e.g. 4g")
	cpus := fs.String("cpus", "", "build CPU cap, e.g. 2")
	pull := fs.Bool("pull", false, "docker build --pull (refresh base images)")
	secrets := fs.String("build-secret", "", "comma-separated env var names passed as BuildKit secrets")
	namespace := fs.String("namespace", "", "registry namespace (GHCR owner) (or VYZORIX_BUILD_NAMESPACE)")
	repo := fs.String("repo", "", "registry repository (or VYZORIX_BUILD_REPO)")
	dryRun := fs.Bool("dry-run", false, "build, but publish nothing")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	// The recipe's `abi` may make --device optional, but a credential is still
	// needed to resolve the ABIs from the server when it does not.
	if err := requireAuth(base, orgID, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	recipe, err := os.ReadFile(*file)
	if err != nil {
		ui.New(stderr).Error("could not read %s: %v", *file, err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	printer.Step("Building for %s", deviceLabel(*device))

	outcome, err := client.Build(ctx, recipe, deploycli.BuildOptions{
		Version:      *version,
		Device:       *device,
		Org:          orgID,
		ManifestPath: *out,
		ProjectDir:   *projectDir,
		DryRun:       *dryRun,
		Publish: deploycli.Publish{
			Backend:       *publish,
			Namespace:     resolve(*namespace, "VYZORIX_BUILD_NAMESPACE", ""),
			Repo:          resolve(*repo, "VYZORIX_BUILD_REPO", ""),
			Visibility:    "public",
			DeviceBackend: *deviceBackend,
			RecordBackend: *recordBackend,
		},
		Limits: buildLimits(*timeout, *memory, *cpus, *pull, *secrets),
	}, printer)
	if err != nil {
		return reportError(err, stderr)
	}

	deploycli.PrintBuildReport(printer, outcome)

	return exitOK
}

// deviceLabel renders a device id for a step line, tolerating its absence.
func deviceLabel(device string) string {
	if device == "" {
		return "the recipe's abi"
	}

	return device
}

// runSecrets implements `vyzorix secrets set|list|unset`.
func runSecrets(ctx context.Context, args []string, stdout, stderr *os.File) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: vyzorix secrets set|list|unset ...")

		return exitUsage
	}

	switch args[0] {
	case "set":
		return runSecretsSet(ctx, args[1:], stdout, stderr)
	case "list":
		return runSecretsList(ctx, args[1:], stdout, stderr)
	case "unset":
		return runSecretsUnset(ctx, args[1:], stdout, stderr)
	default:
		ui.New(stderr).Error("unknown secrets command %q", args[0])

		return exitUsage
	}
}

func runSecretsSet(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("secrets set", flag.ContinueOnError)
	fs.SetOutput(stderr)

	device := fs.String("device", "", "target device id (required)")
	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")

	rest, err := parseInterspersed(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(rest) != 2 {
		_, _ = fmt.Fprintln(stderr, "usage: vyzorix secrets set --device <id> --org <id> <app> KEY=VALUE")

		return exitUsage
	}

	app := rest[0]

	key, value, err := deploycli.SplitAssignment(rest[1])
	if err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	if err := requireDeploy(base, orgID, *device, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	if err := client.SetSecret(ctx, *device, app, key, value); err != nil {
		return reportError(err, stderr)
	}

	// The value is never echoed; the name is what confirms the write.
	printer.Success("Set %s in %s", key, app)

	return exitOK
}

func runSecretsList(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("secrets list", flag.ContinueOnError)
	fs.SetOutput(stderr)

	device := fs.String("device", "", "target device id (required)")
	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")

	rest, err := parseInterspersed(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(rest) != 1 {
		_, _ = fmt.Fprintln(stderr, "usage: vyzorix secrets list --device <id> --org <id> <app>")

		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	if err := requireDeploy(base, orgID, *device, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	printer.Step("Secrets for %s", rest[0])

	if err := client.ListSecrets(ctx, *device, rest[0], printer); err != nil {
		return reportError(err, stderr)
	}

	return exitOK
}

func runSecretsUnset(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("secrets unset", flag.ContinueOnError)
	fs.SetOutput(stderr)

	device := fs.String("device", "", "target device id (required)")
	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")

	rest, err := parseInterspersed(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(rest) != 2 {
		_, _ = fmt.Fprintln(stderr, "usage: vyzorix secrets unset --device <id> --org <id> <app> KEY")

		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	if err := requireDeploy(base, orgID, *device, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	if err := client.UnsetSecret(ctx, *device, rest[0], rest[1]); err != nil {
		return reportError(err, stderr)
	}

	printer.Success("Unset %s in %s", rest[1], rest[0])

	return exitOK
}

// reportError prints an error and picks the exit code: a server refusal is 1 with
// the server's reason verbatim; anything else is 2.
func reportError(err error, stderr *os.File) int {
	ui.New(stderr).Error("%s", err)

	if deploycli.IsRefusal(err) {
		return exitRefused
	}

	return exitUsage
}

// resolveSettings resolves the server, org and credential for a command from the
// flag, then the environment, then the saved config — the order a user expects:
// an explicit flag wins, an environment variable is next, and a saved login is
// the fallback. It reports false (having printed the cause) when the config
// cannot be read.
func resolveSettings(serverFlag, orgFlag string, stderr *os.File) (string, string, deploycli.Auth, bool) {
	saved, err := config.Load()
	if err != nil {
		ui.New(stderr).Error("could not read config: %v", err)

		return "", "", deploycli.Auth{}, false
	}

	server := resolve(serverFlag, "VYZORIX_SERVER", saved.Server)
	org := resolve(orgFlag, "VYZORIX_ORG", saved.Org)

	auth := deploycli.Auth{
		APIKey:           resolve("", "VYZORIX_API_KEY", saved.APIKey),
		DeployCredential: resolve("", "VYZORIX_DEPLOY_CREDENTIAL", saved.Credential),
	}

	return server, org, auth, true
}

// resolve picks the first non-empty value: an explicit flag, then an environment
// variable, then the saved config.
func resolve(flagValue, envKey, saved string) string {
	if flagValue != "" {
		return flagValue
	}

	if v := os.Getenv(envKey); v != "" {
		return v
	}

	return saved
}

// requireAuth checks the two values every authenticated command needs.
func requireAuth(server, org string, auth deploycli.Auth) error {
	if server == "" {
		return errors.New("--server or VYZORIX_SERVER is required; run `vyzorix login`")
	}

	if org == "" {
		return errors.New("--org or VYZORIX_ORG is required; run `vyzorix login`")
	}

	if !auth.Valid() {
		return errors.New("no credential: run `vyzorix login` or set VYZORIX_API_KEY or VYZORIX_DEPLOY_CREDENTIAL")
	}

	return nil
}

// requireDeploy is requireAuth plus the device a deploy or secret write needs.
func requireDeploy(server, org, device string, auth deploycli.Auth) error {
	if err := requireAuth(server, org, auth); err != nil {
		return err
	}

	if device == "" {
		return errors.New("--device is required")
	}

	return nil
}

// runInstanceRole grants or revokes deployment-wide authority.
//
// It calls the server rather than the database: the server owns the rules (no
// self-changes, never the last admin) and audits the change with the caller's
// identity, which a direct database edit could not do. When no server can answer
// because no admin is left, the deployment is recovered declaratively with
// VYZORIX_INSTANCE_ADMINS on the server, which is reconciled at boot.
func runInstanceRole(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("instance-role", flag.ContinueOnError)
	fs.SetOutput(stderr)

	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")
	email := fs.String("email", "", "email address of the user")
	name := fs.String("name", "", "the user's display name (required with --email: the lookup needs both)")
	id := fs.String("id", "", "user id of the user (alternative to --email)")
	role := fs.String("role", "", "instance_admin or none")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	if *role == "" {
		ui.New(stderr).Error("--role is required (instance_admin or none)")

		return exitUsage
	}

	if (*email == "") == (*id == "") {
		ui.New(stderr).Error("pass exactly one of --email or --id")

		return exitUsage
	}

	// The lookup needs both facts, so a request naming only the address cannot resolve.
	if *email != "" && *name == "" {
		ui.New(stderr).Error("--name is required with --email: the lookup needs both to identify the account")

		return exitUsage
	}

	parsed, err := deploycli.ParseInstanceRole(*role)
	if err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	if err := requireAuth(base, orgID, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	target := *id
	if *email != "" {
		// The endpoint takes an id, so an address is resolved first. A missing
		// account is reported as such rather than as a failed write.
		resolved, err := client.FindUserIDByEmail(ctx, *email, *name)
		if err != nil {
			return reportError(err, stderr)
		}

		target = resolved
	}

	printer.Step("Setting instance role for %s to %s", target, parsed)

	if err := client.SetInstanceRole(ctx, target, parsed); err != nil {
		return reportError(err, stderr)
	}

	printer.Success("Instance role updated")

	return exitOK
}

// runInstanceAdmins lists the deployment's administrators, so an operator can see
// the state they are about to change.
func runInstanceAdmins(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("instance-admins", flag.ContinueOnError)
	fs.SetOutput(stderr)

	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")

	if err := fs.Parse(args); err != nil {
		return exitUsage
	}

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}

	if err := requireAuth(base, orgID, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	admins, err := client.ListInstanceAdmins(ctx)
	if err != nil {
		return reportError(err, stderr)
	}

	if len(admins) == 0 {
		printer.Detail("no instance admins")

		return exitOK
	}

	printer.Step("%d instance admin(s)", len(admins))

	for _, a := range admins {
		printer.Detail("%s  %s", a.Email, a.ID)
	}

	return exitOK
}

// parseInterspersed parses flags that may be interleaved with positional
// arguments. The flag package stops at the first positional argument, but the
// contract documents `secrets set <app> KEY=VALUE --device <id>` (§9b.6), so the
// positionals are collected while the remaining `-flag` arguments are still
// parsed.
func parseInterspersed(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string

	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}

		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}

		positional = append(positional, args[0])
		args = args[1:]
	}
}

// runDocker toggles the device's docker runtime, and waits for it.
//
// The server owns the work: PUT /v1/device/:imei/docker dispatches DOCKER_ENABLE or
// DOCKER_DISABLE, and the device downloads the on-demand assets (gVisor, the docker
// CLI and its engine), installs them and writes the setting. The CLI polls the
// read half until the device reports ready, so "docker is ready" is the server's
// answer and not an assumption.
func runDocker(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("docker", flag.ContinueOnError)
	fs.SetOutput(stderr)

	device := fs.String("device", "", "target device id (required)")
	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")
	wait := fs.Bool("wait", true, "wait until the device reports ready (see --no-wait)")
	noWait := fs.Bool("no-wait", false, "return as soon as the server accepts the toggle")
	timeout := fs.Int("timeout", 900, "seconds to wait when --wait")

	rest, err := parseInterspersed(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(rest) != 1 {
		_, _ = fmt.Fprintln(stderr, "usage: vyzorix docker --device <id> on|off|status [--no-wait]")
		_, _ = fmt.Fprintln(stderr, "       on    install gVisor + the engine and switch docker on")
		_, _ = fmt.Fprintln(stderr, "       off   switch it off")
		_, _ = fmt.Fprintln(stderr, "       status  what the server last heard from the device")

		return exitUsage
	}
	action := rest[0]

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}
	if err := requireDeploy(base, orgID, *device, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	switch action {
	case "status":
		state, err := client.DockerStatus(ctx, *device)
		if err != nil {
			ui.New(stderr).Error("%s", err)

			return exitRefused
		}

		printDockerState(printer, *device, state)

		return exitOK
	case "on", "off":
	default:
		ui.New(stderr).Error("unknown docker action %q: use on, off or status", action)

		return exitUsage
	}

	enabled := action == "on"
	printer.Step("%s docker on %s", actionLabel(enabled), *device)
	state, err := client.SetDocker(ctx, *device, enabled)
	if err != nil {
		ui.New(stderr).Error("%s", err)

		return exitRefused
	}
	printDockerState(printer, *device, state)

	if !enabled || !*wait || *noWait {
		return exitOK
	}

	// The device reports `provisioning` while it installs; only `ready` means the
	// next terminal has docker.
	deadline := time.Now().Add(time.Duration(*timeout) * time.Second)
	last := state.State
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)

		state, err = client.DockerStatus(ctx, *device)
		if err != nil {
			ui.New(stderr).Error("%s", err)

			return exitRefused
		}

		if state.State != last {
			printer.Step("docker: %s", state.State)
			last = state.State
		}

		switch state.State {
		case "ready":
			printDockerState(printer, *device, state)
			printer.Success("docker is ready on %s", *device)

			return exitOK
		case "failed":
			printDockerState(printer, *device, state)
			ui.New(stderr).Error("provisioning failed: %s", state.FailureReason)

			return exitRefused
		case "cancelled", "disabled":
			printDockerState(printer, *device, state)

			return exitRefused
		}
	}

	ui.New(stderr).Error("timed out after %ds waiting for docker; run `vyzorix docker --device %s status`", *timeout, *device)

	return exitRefused
}

func actionLabel(enabled bool) string {
	if enabled {
		return "Enabling"
	}

	return "Disabling"
}

// printDockerState prints what the server knows, including the device's own words
// when a step failed.
func printDockerState(printer *ui.Printer, device string, state *deploycli.DockerState) {
	printer.Fields([][2]string{
		{"device", device},
		{"docker", state.State},
		{"enabled", fmt.Sprintf("%t", state.Enabled)},
	})
	if state.Result != "" {
		printer.Detail("%s", state.Result)
	}
	if state.FailureReason != "" {
		printer.Detail("%s", state.FailureReason)
	}
}

// runShell toggles the device's wireless-debugging shell and waits for it.
//
// The device pairs with the one-time code the user reads from Settings → Wireless
// debugging, discovers the pairing/connect ports over mDNS, and verifies with
// `adb shell echo`. `ready` means a verified shell exists (tier 2: uid 2000, not
// root). A re-enable needs no code: the pairing key stays on the device.
func runShell(ctx context.Context, args []string, stdout, stderr *os.File) int {
	fs := flag.NewFlagSet("shell", flag.ContinueOnError)
	fs.SetOutput(stderr)

	device := fs.String("device", "", "target device id (required)")
	server := fs.String("server", "", "server base URL (or VYZORIX_SERVER)")
	org := fs.String("org", "", "organization id (or VYZORIX_ORG)")
	code := fs.String("code", "", "pairing code from the Wireless debugging dialog (first setup)")
	host := fs.String("host", "", "optional ip or ip:port when mDNS cannot find the device")
	wait := fs.Bool("wait", true, "wait until the device reports ready (see --no-wait)")
	noWait := fs.Bool("no-wait", false, "return as soon as the server accepts the toggle")
	timeout := fs.Int("timeout", 900, "seconds to wait when --wait")

	rest, err := parseInterspersed(fs, args)
	if err != nil {
		return exitUsage
	}
	if len(rest) != 1 {
		_, _ = fmt.Fprintln(stderr, "usage: vyzorix shell --device <id> on|off|status [--code N] [--host ip:port]")
		_, _ = fmt.Fprintln(stderr, "       on      pair (first time) and switch the shell tier on")
		_, _ = fmt.Fprintln(stderr, "       off     switch it off; the pairing key is kept")
		_, _ = fmt.Fprintln(stderr, "       status  what the server last heard from the device")

		return exitUsage
	}
	action := rest[0]

	base, orgID, auth, ok := resolveSettings(*server, *org, stderr)
	if !ok {
		return exitUsage
	}
	if err := requireDeploy(base, orgID, *device, auth); err != nil {
		ui.New(stderr).Error("%s", err)

		return exitUsage
	}

	client := deploycli.NewClient(base, orgID, auth)
	printer := ui.New(stdout)

	switch action {
	case "status":
		state, err := client.ShellStatus(ctx, *device)
		if err != nil {
			ui.New(stderr).Error("%s", err)

			return exitRefused
		}
		printShellState(printer, *device, state)

		return exitOK
	case "on", "off":
	default:
		ui.New(stderr).Error("unknown shell action %q: use on, off or status", action)

		return exitUsage
	}

	enabled := action == "on"
	printer.Step("%s the shell on %s", actionLabel(enabled), *device)
	state, err := client.SetShell(ctx, *device, enabled, *code, *host)
	if err != nil {
		ui.New(stderr).Error("%s", err)

		return exitRefused
	}
	printShellState(printer, *device, state)

	if !enabled || !*wait || *noWait {
		return exitOK
	}

	deadline := time.Now().Add(time.Duration(*timeout) * time.Second)
	last := state.State
	for time.Now().Before(deadline) {
		time.Sleep(3 * time.Second)

		state, err = client.ShellStatus(ctx, *device)
		if err != nil {
			ui.New(stderr).Error("%s", err)

			return exitRefused
		}
		if state.State != last {
			printer.Step("shell: %s", state.State)
			last = state.State
		}

		switch state.State {
		case "ready":
			printShellState(printer, *device, state)
			printer.Success("shell is ready on %s", *device)

			return exitOK
		case "failed":
			printShellState(printer, *device, state)
			ui.New(stderr).Error("shell setup failed: %s", state.FailureReason)

			return exitRefused
		case "cancelled", "disabled":
			printShellState(printer, *device, state)

			return exitRefused
		}
	}

	ui.New(stderr).Error("timed out after %ds waiting for the shell; run `vyzorix shell --device %s status`", *timeout, *device)

	return exitRefused
}

// printShellState prints what the server knows, including the device's own words
// when a step failed.
func printShellState(printer *ui.Printer, device string, state *deploycli.ShellState) {
	printer.Fields([][2]string{
		{"device", device},
		{"shell", state.State},
		{"enabled", fmt.Sprintf("%t", state.Enabled)},
	})
	if state.Result != "" {
		printer.Detail("%s", state.Result)
	}
	if state.FailureReason != "" {
		printer.Detail("%s", state.FailureReason)
	}
}

func usage(out *os.File) {
	_, _ = fmt.Fprint(out, `Vyzorix Deploy CLI - push manifests and secrets to your fleet

  This is the deploy side. To reach a device's own APIs (camera, battery, wifi,
  apps) run the Vyzorix CLI inside the device's container.

  Install:
    curl -fsSL https://raw.githubusercontent.com/VinnsEdesigner/vyzorix-cli/main/install.sh | sh
    # Or with Go 1.27+:
    go install github.com/VinnsEdesigner/vyzorix-cli/cmd/vyzorix@latest

  Usage:
    vyzorix login   --server URL --api-key KEY [--org ORG] [--device DEV]
    vyzorix whoami  [--device DEV]
    vyzorix logout
    vyzorix build   --device DEV [--file vyzorix.build.toml] [--manifest-out vyzorix.toml]
    vyzorix deploy  --device DEV [--org ORG] [--file vyzorix.toml] [--dry-run] [--build]
    vyzorix secrets set   --device DEV <app> KEY=VALUE
    vyzorix secrets list  --device DEV <app>
    vyzorix secrets unset --device DEV <app> KEY
    vyzorix docker  --device DEV on|off|status [--no-wait]
    vyzorix shell   --device DEV on|off|status [--code N] [--host ip:port]
    vyzorix instance-admins
    vyzorix instance-role  --email EMAIL --name NAME --role instance_admin|none

  Run vyzorix login once. It saves the server, the org and the credential, so
  deploy and secrets need only the device. A flag or an environment variable
  overrides a saved value.

  'vyzorix build' delegates to vyzorix-builder (found via $VYZORIX_BUILDER or on
  PATH) to compile and publish the recipe's artifacts, then renders the manifest
  from what it produced. 'vyzorix deploy --build' runs both.

  'vyzorix docker on' installs the docker runtime on the device. Nothing is bundled
  in the app: the device downloads gVisor and the engine on demand (~90 MB),
  installs them and switches docker on. The command waits until the server reports
  the device ready, so when it returns you can open a terminal and run docker ps.
  'off' reverses the setting, and 'status' prints what the server last heard.

  'vyzorix shell on' switches the device's wireless-debugging shell tier on. Enable
  Developer options → Wireless debugging, open "Pair device with pairing code", and
  pass the code once: the device discovers the pairing and connect ports over mDNS,
  pairs, connects and verifies with adb shell. Tier 2 is a uid-2000 shell (pm, am,
  dumpsys, the full logcat) — not root, which stays tier 3. A re-enable needs no
  code, and when the shell is ready SHELL_EXEC commands run through it.

  'vyzorix instance-role' grants or revokes deployment-wide authority. It calls the
  server, which owns the rules: you cannot change your own role, and the last
  instance admin cannot be removed. When no server can answer because no admin is
  left, recover with VYZORIX_INSTANCE_ADMINS on the server, or the API binary's
  'instance-role' command, which edits the database directly.

  Flags come before the positional arguments.

  Environment:
    VYZORIX_SERVER              server base URL
    VYZORIX_ORG                 organization id
    VYZORIX_API_KEY             user API key (reaches many devices)
    VYZORIX_DEPLOY_CREDENTIAL   device-scoped CI token (reaches one device)
    VYZORIX_CONFIG              config file path (default ~/.config/vyzorix/config.toml)
    VYZORIX_BUILDER             path to vyzorix-builder
    VYZORIX_BUILD_NAMESPACE     registry namespace for --publish
    VYZORIX_BUILD_REPO          registry repository for --publish

  Set exactly one credential.
  `)
}

// buildLimits turns the build flags into the request's limits block. An empty
// result (all zero) is nil, so the builder's own default applies.
func buildLimits(timeout int, memory, cpus string, pull bool, secrets string) *deploycli.Limits {
	var ids []string
	for _, s := range strings.Split(secrets, ",") {
		if s = strings.TrimSpace(s); s != "" {
			ids = append(ids, s)
		}
	}

	if timeout == 0 && memory == "" && cpus == "" && !pull && len(ids) == 0 {
		return nil
	}

	return &deploycli.Limits{
		TimeoutSeconds: timeout,
		Memory:         memory,
		CPUS:           cpus,
		Pull:           pull,
		SecretIDs:      ids,
	}
}
