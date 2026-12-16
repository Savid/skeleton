# skeleton

A Go daemon (`skeletond`) serving a spec-first HTTP API and an embedded React
UI from one static binary. Running it shows a home page with the daemon's
health, kept live over server-sent events. Its rules are tests and lint, not
review notes: generated code matches the spec, every operation is served,
imports respect boundaries, every style value is a contrast-checked token,
every story is a browser test in both themes.

Clone it as a base, or lift a part below. Rules and layout:
[AGENTS.md](AGENTS.md), [web/AGENTS.md](web/AGENTS.md).

## Quick start

Go 1.27 and golangci-lint 2.16 (`.tool-versions`), and pnpm 12
([standalone install](https://pnpm.io/installation) needs no Node). pnpm
downloads the Node 26 that `package.json` pins (`devEngines`) and runs every
pnpm command and `make` target with it; a bare `node` or an editor uses
whatever is on `PATH`, and npm refuses to run in the repo on another Node.
Behind a proxy or offline, set pnpm's `nodeDownloadMirrors`.

```bash
pnpm install
pnpm --dir web exec playwright install --only-shell chromium
make build WEB=1 && build/bin/skeletond   # http://127.0.0.1:8080; -h lists flags
make audit                                # checks and a Chromium smoke test
```

UI work: `make run` and `pnpm --dir web dev` (:5173, proxies `/api/`).
`make storybook` (:6006). `make help` lists targets.

## Parts

What each does, and where it lives.

- **Spec-first API.** `api/openapi.yaml` generates the Go server (ogen,
  `api/rest/`) and the web client (hey-api: types, Zod schemas, TanStack Query
  options, `web/src/api/`); `make generate-check` fails on stale output. The
  daemon serves the spec at `/openapi.yaml`. `api/`, `web/openapi-ts.config.ts`,
  `web/src/lib/api-client.ts`.
- **Daemon.** Flags, slog (text or JSON), graceful shutdown, RFC 9457 problem
  errors. `cmd/skeletond/`, `internal/server/{server,operations}.go`,
  `web/src/lib/problem.ts`.
- **Browser hardening.** Nothing authenticates the daemon, so it refuses what
  a web page could abuse: a Host it was not given (DNS rebinding; IPs and
  localhost pass, `-allowed-host` adds names) and a browser's cross-origin
  write (`http.CrossOriginProtection`), each as a 403 problem. Every response
  refuses sniffing, framing, cross-origin referrers and reads, and powerful
  browser features; API answers are never cached. The page's
  Content-Security-Policy allows same-origin resources and, by hash, the
  injected configuration, nothing else inline, and enforces Trusted Types;
  `make smoke` runs the built UI under it in Chromium.
  `internal/server/security.go`, `internal/ui/handler.go`, `web/e2e/`.
  Stdlib only.
- **Config in the page.** `getConfig`'s JSON is injected into `index.html`;
  the UI validates it and seeds the query cache before the first render.
  `internal/ui/handler.go`, `web/index.html`,
  `web/src/lib/{config,query-client}.ts`, `web/src/hooks/useConfig/`.
- **Request IDs.** `X-Request-Id` (the proxy's or a new one) is echoed and
  added to every log line in the request; access log at debug, warn on 5xx.
  `internal/server/{requestid,accesslog}.go`. Stdlib only.
- **Event stream.** ogen routes and encodes SSE. The UI validates each
  snapshot and cancels pending health reads before updating the query cache.
  After a disconnect or 15 seconds without a valid snapshot it marks the
  last answer stale and reconnects with backoff.
  `internal/server/{sse,stream,contract_test}.go`,
  `web/src/hooks/useEventStream/`.
- **Embedded SPA.** `web/dist` embedded; index fallback for client routes, 404
  for `/api/` and missing assets, immutable `assets/`. `web/embed.go`,
  `internal/ui/`. Stdlib only.
- **Import boundaries.** Who may import what, as a Go test, with lint twins.
  `internal/testutil/importguard/`, `api/generation_test.go`, `.golangci.yml`
  (`depguard`, `forbidigo`).
- **Web stack.** Vite, React 19 with React Compiler, TypeScript, Tailwind 4,
  TanStack Router (file routes) and Query, not-found and error pages. `web/src/{routes,pages,components}/`,
  `web/src/main.tsx`.
- **Design tokens.** One `@theme` of light/dark colour pairs and sizes with
  Tailwind's defaults removed, so only tokens compile; tests check contrast in
  both themes; Storybook Foundations pages document them. `web/src/styles/`,
  `web/src/design-docs/`, `web/.claude/rules/styling.md`.
- **Tests.** Go with `-race`; Vitest in jsdom; every story in Chromium under
  each colour scheme, failing on accessibility violations, console errors and
  unmocked `/api/` calls; MSW handlers shared by both; the event stream's
  schedule on a fake clock (`testing/synctest`); and `make smoke`, the built
  binary's page in Chromium with a 150 KiB gzip budget for production JS.
  `web/vitest.config.ts`, `web/.storybook/`,
  `web/src/test-utils/`, `web/e2e/`.
- **Lint.** golangci-lint, eslint (React Compiler, token-only classes, zero
  warnings), prettier, knip, Redocly, govulncheck, pnpm audit, tidy check.
  `.golangci.yml`,
  `web/eslint.config.js`, `knip.ts`, `.redocly.yaml`.
- **Image and CI.** Static binary on distroless, nonroot, cross-built for any
  architecture without emulation; base images pinned by digest and actions by
  commit, with weekly grouped Dependabot updates for images, actions, Go
  modules and web packages (`.github/dependabot.yml`). Reached by a name
  (a proxy, a service name), the container needs `-allowed-host <name>`.
  CI runs api, go, web and image jobs and builds the
  image without pushing it. `Dockerfile`, `.github/workflows/ci.yml`.
- **Agent guidance.** `AGENTS.md`, `web/AGENTS.md`, `web/.claude/rules/`,
  `.agents/skills/` (also `.claude/skills`).

Not included: storage, authentication (the spec declares none), TLS, metrics or
tracing, environment or file configuration (flags only), image publishing.

## Renaming

In a clean checkout, run the following once. Use a lowercase application
name, without the daemon's final `d`.

```bash
make init NAME=myapp MODULE=github.com/your-org/myapp
```

This renames the daemon to `myappd`, rewrites imports, build files and UI
names, then regenerates and formats the code. Review the changes and update
`.github/CODEOWNERS` for your team. Commit the rename before `make audit`
because the generated-code check compares against Git.

The health check is the placeholder domain: `getHealth` and `Health` in the
spec, the stream's `health` event (`internal/server/stream.go`), `HomePage` and
`HealthCard`, and `test-utils/handlers/health.ts`. Replace it with yours.

## License

[MIT](LICENSE)
