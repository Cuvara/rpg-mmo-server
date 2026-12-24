#!/usr/bin/env node
/**
 * Runs the capture suite with an @playwright/test that is already installed somewhere else (a StudioHub checkout).
 * Nothing is installed into this repo and no node_modules is created: the module path is handed to Node through
 * NODE_PATH, so `import '@playwright/test'` in the config and the spec resolves to the same single copy as the CLI.
 *
 * Usage: node run.mjs [playwright test arguments, e.g. --list or -g 05-stack-logs]
 * Exit codes: 0 passed (skips allowed), 1 a step failed, 2 bad configuration, 3 no usable @playwright/test.
 */
import { spawn } from 'node:child_process'
import { existsSync, mkdtempSync, readFileSync, rmSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { delimiter, dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const args = process.argv.slice(2)
const listOnly = args.includes('--list')
const fail = (code, message) => { console.error(`capture: ${message}`); process.exit(code) }

// 1. Configuration. Values come from the environment only; none is printed.
if (!listOnly) {
  const missing = ['DEMO_CONSOLE_URL', 'DEMO_USER', 'DEMO_PASSWORD'].filter((name) => !(process.env[name] ?? '').trim())
  if (missing.length) fail(2, `missing required environment variable(s): ${missing.join(', ')}. See capture/README.md.`)
  for (const name of ['DEMO_CONSOLE_URL', 'DEMO_SITE_URL']) {
    const raw = (process.env[name] ?? '').trim()
    if (!raw) continue
    let url
    try { url = new URL(raw) } catch { fail(2, `${name} is not a valid URL.`) }
    if (!/^https?:$/.test(url.protocol)) fail(2, `${name} must be an http(s) URL.`)
    if (/^(localhost|127\.|\[?::1\]?$|0\.0\.0\.0)/i.test(url.hostname) && process.env.DEMO_ALLOW_LOCAL !== '1') {
      fail(2, `${name} points at this machine. The walkthrough must be captured from the live deployment (set DEMO_ALLOW_LOCAL=1 only for a dry run).`)
    }
  }
  if (!(process.env.DEMO_SITE_URL ?? '').trim()) console.warn('capture: DEMO_SITE_URL is not set; the public-site steps (01, 11-15) will be skipped.')
}

// 2. Find an installed @playwright/test.
const candidates = [
  process.env.PLAYWRIGHT_NODE_MODULES,
  process.env.STUDIOHUB_DIR && join(process.env.STUDIOHUB_DIR, 'node_modules'),
  'C:/Workspaces/UnityIndie/feat-deploy-k3-eng-gaps/node_modules',
  'C:/Workspaces/UnityIndie/StudioHub/node_modules',
].filter(Boolean).map((p) => resolve(p))
const modules = candidates.find((p) => existsSync(join(p, '@playwright', 'test', 'cli.js')))
if (!modules) {
  fail(3, `no installed @playwright/test found. Set PLAYWRIGHT_NODE_MODULES (or STUDIOHUB_DIR) to a node_modules that has it. Looked in ${candidates.length} place(s).`)
}
const cli = join(modules, '@playwright', 'test', 'cli.js')
let version = 'unknown'
try { version = JSON.parse(readFileSync(join(modules, '@playwright', 'test', 'package.json'), 'utf8')).version } catch { /* keep unknown */ }
console.log(`capture: using @playwright/test ${version} from an external node_modules`)

// 3. Run. Session cache and small state live in a temp dir that is deleted afterwards.
const stateDir = mkdtempSync(join(tmpdir(), 'demo-walkthrough-'))
const env = {
  ...process.env,
  NODE_PATH: [modules, process.env.NODE_PATH].filter(Boolean).join(delimiter),
  DEMO_STATE_DIR: stateDir,
  ...(listOnly ? { DEMO_LIST_ONLY: '1' } : {}),
}
const child = spawn(process.execPath, [cli, 'test', '--config', join(here, 'playwright.config.ts'), ...args], { cwd: here, env, stdio: 'inherit' })
child.on('error', (error) => { rmSync(stateDir, { recursive: true, force: true }); fail(3, `could not start Playwright: ${error.message}`) })
child.on('exit', (code, signal) => {
  rmSync(stateDir, { recursive: true, force: true })
  process.exit(code ?? (signal ? 1 : 0))
})
