---
created: 2026-12-08T19:09:13Z
branch: main
trigger: manual
restored: true
topic: macmini-single-node-version
---

# Handoff: One Node version and one package store on the macmini

## Goal
Save disk on the macmini (and the immunemac) by running a single Node (pinned LTS 24 through nvm, not Homebrew) and one shared copy of libraries (pnpm store). Scope: the JS apps the macmini serves, as registered in `~/c/server` (Caddyfile, routes). Forks I maintain (twenty, cal.diy) need extra care so upstream merges stay clean.

## Current State
- twenty (macmini, ~/c/twenty): DONE. pnpm 11.29 under nvm Node 24.22.2, commit `2bc69a7c`. Full `twenty-build.sh` and `./serve` validated; site healthy.
- cal.diy (macmini, ~/c/cal.diy): on Yarn 4.12 + nvm Node 24, commit `971355e165`, deployed with an uncached build, healthy. Yarn kept on purpose (see decisions).
- `~/.yarnrc.yml` on the macmini sets `nmMode: hardlinks-global` (forks' node_modules hardlink a shared Yarn store under ~/.yarn/berry/store).
- `~/n` (n-managed Node 18/20) deleted from the macmini, plus its PATH line in ~/.zshrc. Abandoned cal.diy branch `pnpm-migration` deleted.
- pnpm 11 installed globally under nvm Node 24 on the macmini (`npm i -g pnpm@11`). The immunemac has pnpm 11.20 from Homebrew and NO nvm Node 24 yet.
- NOT started: inventory of the other macmini apps (step 1 of the original plan); aligning owned apps to Node 24 + pnpm 11; removing Homebrew node/node@24/pnpm 10; cache cleanup.

## Key Decisions
- Node 24 LTS through nvm, not Homebrew — user's choice; brew's node@24 aborts against the pinned simdjson (twenty) and brew bumps majors on upgrade.
- Stay on pnpm, don't move everything to Yarn — measured: only ~195 MB of the forks' content overlaps the pnpm store; Yarn keeps a zip cache on top of the unpacked store.
- twenty on pnpm, additive — new pnpm-workspace.yaml + pnpm-lock.yaml; yarn.lock and root package.json untouched so upstream merges stay clean. `pmOnFail: ignore`, `nodeLinker: hoisted`, resolutions translated to `overrides`, yarn patches reused via patchedDependencies, `allowBuilds: false` list (yarn had enableScripts: false), `@swc/core` pinned 1.15.18, `nx.json` cli.packageManager = pnpm.
- cal.diy stays on Yarn (user accepted) — it relies on Yarn's exact hoisting for undeclared imports; pnpm's flat layout put ~90 packages at different versions (zustand 5 vs 4, etc.), only some caught by type checks.
- Commit on the macmini, where changes are validated (production services rule).

## Modified Files
- macmini ~/c/twenty (committed 2bc69a7c): pnpm-workspace.yaml, pnpm-lock.yaml, nx.json, serve, packages/{twenty-front,twenty-server,twenty-utils}/package.json
- macmini ~/c/twenty/twenty-build.sh (untracked, in .git/info/exclude): now `pnpm install --filter <pkg>...`
- macmini ~/c/cal.diy (committed 971355e165): serve (NODE_BIN -> nvm v24)
- macmini ~/.yarnrc.yml (new), ~/.zshrc (n line removed)
- This repo on the immunemac: clean apart from this handoff.

## Failed Approaches
- cal.diy on pnpm (hoisted): needed linkWorkspacePackages, verifyDepsBeforeRun: false (else postinstall -> pnpm run -> pnpm install recursion), dedupeDirectDeps (else app-store symlink loop in Turbopack), overrides for next peer and a packageExtension for google-auth-library; then zustand and ~90 other placement differences. Abandoned.
- Wiping node_modules with a recursive find also deletes apps/web/.next/node_modules (Turbopack's hashed links) -> cal.diy 500s. Prune .next. (Saved as a memory.)
- Running a failing build in a production checkout rewrites .next / deletes dist. Build in a worktree or back up first (`cp -cR` clone on APFS).
- `yarn install` on Yarn 4 doesn't relink when nmMode changes unless node_modules is removed.
- Turbo can restore a cached .next whose links point at an older layout; use TURBO_FORCE=true after layout changes.

## Files to Read
- `~/c/server/Caddyfile` and `~/c/server/routes.yml` on the macmini — which apps are served
- `~/c/twenty/pnpm-workspace.yaml` — the pattern for forks on pnpm
- `~/c/cal.diy/serve` and `~/c/twenty/serve` on the macmini — how Node 24 is picked

## Next Steps
1. Inventory every JS app the macmini serves (from ~/c/server): Node binary actually used (lsof the running process; ps shows only "node"), engines/.nvmrc, package manager + lockfile, pnpm version, native addons, node_modules size, owned vs fork.
2. Ask the user to confirm Node 24 for owned apps, then migrate them one by one to nvm Node 24 + pnpm 11 (convert npm/bun-locked apps to pnpm); reinstall, restart, check, commit per app.
3. Remove Homebrew node, node@24 and pnpm 10 on the macmini once nothing uses them (`brew uses --installed node` first).
4. Clean caches the user approved: ~/.npm (2.3 GB), old pnpm store v10 once no app uses pnpm 10, unused Yarn cache entries; report sizes before/after with df (pnpm clones on APFS make du overcount).
5. immunemac: `nvm install 24`, pnpm 11 under nvm, prune the 5 old nvm versions it has (20.18.1, 20.19.6, 22.12.0, 22.18.0, 25.2.1) after checking local projects.

## Open Questions
- Do the immunemac's dev projects get the same Node 24 / pnpm 11 alignment, and when?
- Should ~/.yarn/berry/cache (4.3 GB, only read at install time) be cleared now that only cal.diy uses Yarn?

## Update (2026-12-08, later session)
Steps 1-4 done on the macmini, step 5 (immunemac) not started.
- Every app runs nvm Node 24.22.2: `~/c/server/serve-in-place.sh` puts it first on PATH (commit 90a7326); blog and yosubee serve set it themselves. nvm default alias is 24; ~/.zshrc adds the v24 bin to PATH.
- Converted to pnpm 11 (committed on the macmini): readability (bun -> node + vitest), torlink (fork; package-lock removed, FORK.md says how to cherry-pick), yosubee, auto-email-classifier, blog_grillermo_com/astro. pnpm 11 needs `allowBuilds` in pnpm-workspace.yaml for packages with install scripts.
- Homebrew node, node@24, yarn, context7-mcp, pi-coding-agent, sentry-wizard and brew's global bun/pnpm/gemini removed; context7-mcp, pi, sentry-wizard, gemini and yarn 1 (for cal.diy's yarnPath) reinstalled as npm globals under nvm 24.
- Deleted: cal.diy-venn worktree (branch kept), node_modules of open-webui-react-native and comunidad-antesis-staging, ~/.yarn/berry/cache, ~/.npm, ~/Library/Caches/pnpm, pnpm store v10, ~/.bun/install/cache. df: 105 -> 123 GiB free.
- Left as is: music-upkeep's vendored navidrome-ui (npm ci, npm ships with Node), virtual-artifact-renderer (fork, own bun in .tools), nvm v22 (claudio/serve pins it), ~/Library/LaunchAgents/services.plist PATH (no nvm entry; serve scripts set their own).
- Open: open-webui-react-native has 4 commits on no remote (main ahead of origin); repo kept until the user decides.

## Update (2026-12-08, immunemac)
- nvm Node 24.22.2 is the only Node: Homebrew node, mongosh and brew's globals removed; nvm 20.18.1, 20.19.6, 22.12.0, 22.18.0, 25.2.1 uninstalled. Globals (pnpm 11, bun, tsc, typescript-language-server, pm2, kapso, claude-auto-retry, mongosh) reinstalled under Node 24.
- `~/.local/bin` holds symlinks (node, npm, npx, pnpm, ...) to the v24.22.2 bin, because running Claude sessions captured a PATH with ~/.local/bin but no nvm. They point at an exact version: update them after `nvm install` of a newer 24.x.
- macmini nvm Node 22 removed too; claudio moved to Node 24 (.nvmrc committed; serve is excluded per machine, edited on both).
- Freed on the immunemac: 37 -> 55 GiB free (pnpm store prune, old nvm versions, build outputs, DerivedData, DeviceSupport, iPhone 16e simulator erased, Qwen3-ASR HF model).
