/** Helpers of the owner-demo capture suite: env, masking, the post-capture text scan, login and screenshots. */
import { existsSync, mkdirSync, readFileSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join, resolve } from 'node:path'
import { expect, type Browser, type BrowserContext, type ElementHandle, type Locator, type Page } from '@playwright/test'

const clean = (value: string | undefined) => (value ?? '').trim()
const stripSlash = (value: string) => value.replace(/\/+$/, '')

/** Environment. Values are read here once and never written to a log, title or annotation. */
export const CONSOLE_URL = stripSlash(clean(process.env.DEMO_CONSOLE_URL))
export const SITE_URL = stripSlash(clean(process.env.DEMO_SITE_URL))
export const DEMO_USER = clean(process.env.DEMO_USER)
export const DEMO_PASSWORD = process.env.DEMO_PASSWORD ?? ''
export const SIGNUP_EMAIL = clean(process.env.DEMO_SIGNUP_EMAIL)
export const SIGNUP_PASSWORD = process.env.DEMO_SIGNUP_PASSWORD ?? ''
export const STACK_NAME_ENV = clean(process.env.DEMO_STACK_NAME)
export const STACK_TIER = clean(process.env.DEMO_STACK_TIER) || 'Starter'
export const HOSTING_STACK_PATH = clean(process.env.DEMO_HOSTING_STACK_PATH)
export const RUN_RELEASE = process.env.DEMO_RUN_RELEASE === '1'
export const RUN_ROLLBACK = process.env.DEMO_RUN_ROLLBACK === '1'
export const PROVISION_TIMEOUT_MS = (Number(process.env.DEMO_PROVISION_TIMEOUT_S) || 300) * 1000

export const SHOT_DIR = clean(process.env.DEMO_SHOT_DIR) ? resolve(clean(process.env.DEMO_SHOT_DIR)) : resolve(__dirname, '..', 'screenshots')
/** Optional caption burnt into every screenshot (e.g. a local-preview label). */
export const SHOT_LABEL = clean(process.env.DEMO_SHOT_LABEL)
export const STATE_DIR = clean(process.env.DEMO_STATE_DIR) || join(tmpdir(), 'demo-walkthrough-state')
const SESSION_FILE = join(STATE_DIR, 'session.json')
const MEMO_FILE = join(STATE_DIR, 'memo.json')

export const CONTEXT_OPTIONS = { viewport: { width: 1440, height: 900 }, locale: 'en-US', deviceScaleFactor: 1 } as const

// ---------------------------------------------------------------------------------------------------------------------
// What counts as sensitive. One list drives the masks, the scan and the llms.txt redaction.
// ---------------------------------------------------------------------------------------------------------------------

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')
const deploymentHosts = [CONSOLE_URL, SITE_URL].flatMap((url) => {
  try { return [new URL(url).hostname] } catch { return [] }
})

/** [category, regex source]. The category name is the only thing a scan failure prints. */
export const CATEGORIES: [string, string][] = [
  ['ipv4', String.raw`\b\d{1,3}(?:\.\d{1,3}){3}\b`],
  ['sslip', String.raw`\b(?:sslip|nip)\.io\b`],
  ['url', String.raw`https?://`],
  ['email', String.raw`[\w.+-]+@[\w-]+(?:\.[\w-]+)+`],
  ['hostname', String.raw`\b[a-z0-9-]+(?:\.[a-z0-9-]+)*\.(?:com|io|net|org|dev|app|cloud|xyz)\b`],
  ['deployment-host', ...(deploymentHosts.length ? [deploymentHosts.map(escapeRe).join('|')] : [String.raw`(?!)`])],
  ['token', String.raw`cuvara_[a-z]+_|\beyJ[\w-]{10,}|\b(?:Bearer|Basic)\s+\S{8,}`],
  ['price', String.raw`[$€£]\s?\d|\b\d[\d,.]*\s?(?:USD|EUR|GBP)\b`],
]
export const SENSITIVE = new RegExp(CATEGORIES.map(([, source]) => `(?:${source})`).join('|'), 'i')

/** Labels whose value is an address, whatever it looks like. */
const ADDRESS_LABEL = /^(?:Address|Host|Hostname|Endpoint|IP|IP address|Domain|URL|Join address|Server address|Connect|Connection)\b/i

// ---------------------------------------------------------------------------------------------------------------------
// Small state kept across tests (and across a worker restart after a failure) in a temp dir outside the repo.
// ---------------------------------------------------------------------------------------------------------------------

export type Memo = { stackName?: string; tokenName?: string }
export function readMemo(): Memo {
  try { return JSON.parse(readFileSync(MEMO_FILE, 'utf8')) as Memo } catch { return {} }
}
export function writeMemo(patch: Memo): void {
  mkdirSync(STATE_DIR, { recursive: true })
  writeFileSync(MEMO_FILE, JSON.stringify({ ...readMemo(), ...patch }))
}

export const randomId = (): string => Math.random().toString(36).slice(2, 10)

// ---------------------------------------------------------------------------------------------------------------------
// Masks and the scan
// ---------------------------------------------------------------------------------------------------------------------

/** Marks inputs whose current value looks sensitive, so the masks below can cover them. */
async function markSensitiveInputs(page: Page): Promise<void> {
  await page.evaluate((source) => {
    const re = new RegExp(source, 'i')
    document.querySelectorAll('input, textarea').forEach((el) => {
      const field = el as HTMLInputElement
      if (field.type === 'password' || re.test(field.value ?? '')) field.setAttribute('data-demo-mask', '1')
    })
  }, SENSITIVE.source)
}

/** Every locator that may show a host, URL, IP, email, token, secret or price. */
export function maskLocators(page: Page): Locator[] {
  return [
    page.locator('input[type="email"], input[type="password"], input[name="username"], input[name="email"], [data-demo-mask]'),
    page.getByRole('button', { name: /^Account menu for / }),
    page.getByTestId('new-agent-token'),
    page.getByRole('region', { name: 'Stack credentials' }),
    // Customer portal: organization name and slug (the small text under the name) in the 'Your organization' card.
    page.getByRole('region', { name: 'Your organization' }).locator('li p'),
    page.locator('dt').filter({ hasText: ADDRESS_LABEL }).locator('xpath=following-sibling::dd[1]'),
    page.locator('pre, code').filter({ hasText: SENSITIVE }),
    page.getByText(SENSITIVE),
  ]
}

/**
 * Fails when the visible text outside the masked elements still matches a sensitive pattern. Prints categories and
 * counts only, never the matching text.
 */
async function scanOutsideMasks(page: Page, masks: Locator[]): Promise<void> {
  const nested = await Promise.all(masks.map((mask) => mask.elementHandles()))
  const handles: ElementHandle[] = nested.flat()
  const found = await page.evaluate(({ els, categories }) => {
    const covered = (node: Node) => els.some((el) => el.contains(node))
    const hits: Record<string, number> = {}
    const res = categories.map(([name, source]) => [name, new RegExp(source, 'i')] as const)
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    for (let node = walker.nextNode(); node; node = walker.nextNode()) {
      const parent = node.parentElement
      if (!parent || /^(SCRIPT|STYLE|NOSCRIPT|TEMPLATE)$/.test(parent.tagName) || covered(node)) continue
      const style = getComputedStyle(parent)
      if (style.display === 'none' || style.visibility === 'hidden') continue
      const text = node.textContent ?? ''
      for (const [name, re] of res) if (re.test(text)) hits[name] = (hits[name] ?? 0) + 1
    }
    return hits
  }, { els: handles, categories: CATEGORIES })
  const summary = Object.entries(found).map(([name, count]) => `${name}x${count}`).join(', ')
  expect(summary, 'sensitive-looking visible text outside the masks (categories only, values withheld)').toBe('')
}

/** Replaces sensitive substrings in the live DOM text with block characters (used for the plain-text llms.txt page). */
export async function redactDomText(page: Page): Promise<void> {
  await page.evaluate((categories) => {
    const res = categories.map(([, source]) => new RegExp(source, 'gi'))
    const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    const nodes: Text[] = []
    for (let node = walker.nextNode(); node; node = walker.nextNode()) nodes.push(node as Text)
    for (const node of nodes) {
      let text = node.textContent ?? ''
      for (const re of res) text = text.replace(re, '██████')
      node.textContent = text
    }
  }, CATEGORIES)
}

/** Lets the page settle: network quiet (best effort) and web fonts loaded. */
export async function settle(page: Page): Promise<void> {
  await page.waitForLoadState('networkidle', { timeout: 10_000 }).catch(() => undefined)
  await page.evaluate(() => document.fonts?.ready).catch(() => undefined)
}

/** Saves SHOT_DIR/<step>.png, full page, after masking and scanning. A failed scan saves nothing. */
export async function capture(page: Page, step: string, extraMasks: Locator[] = []): Promise<void> {
  await settle(page)
  await markSensitiveInputs(page)
  if (SHOT_LABEL) {
    await page.evaluate((label) => {
      const el = document.createElement('div')
      el.textContent = label
      el.setAttribute('style', 'position:fixed;top:0;left:0;right:0;z-index:2147483647;padding:6px 12px;background:#b45309;color:#fff;font:600 14px system-ui,sans-serif;text-align:center')
      document.body.appendChild(el)
    }, SHOT_LABEL)
  }
  const mask = [...maskLocators(page), ...extraMasks]
  await scanOutsideMasks(page, mask)
  mkdirSync(SHOT_DIR, { recursive: true })
  await page.screenshot({
    path: join(SHOT_DIR, `${step}.png`),
    fullPage: true,
    mask,
    maskColor: '#111827',
    animations: 'disabled',
    caret: 'hide',
  })
}

export function shotPath(step: string): string { return join(SHOT_DIR, `${step}.png`) }

// ---------------------------------------------------------------------------------------------------------------------
// Console session
// ---------------------------------------------------------------------------------------------------------------------

const onLogin = (page: Page) => /\/login(\?|$)/.test(`${new URL(page.url()).pathname}${new URL(page.url()).search}`)

/** Fills and submits the console's sign-in form on /login. */
export async function submitLogin(page: Page): Promise<void> {
  if (!DEMO_USER || !DEMO_PASSWORD) throw new Error('DEMO_USER and DEMO_PASSWORD must be set for the console steps.')
  await expect(page.getByRole('heading', { name: 'Sign in' })).toBeVisible()
  await page.getByLabel('Username').fill(DEMO_USER)
  await page.getByLabel('Password').fill(DEMO_PASSWORD)
  await page.getByRole('button', { name: 'Sign in' }).click()
  await expect(page).not.toHaveURL(/\/login(\?|$)/, { timeout: 30_000 })
}

/** A browser context signed in as the demo account. The session is cached in STATE_DIR so only one login happens. */
export async function authedPage(browser: Browser, path = '/'): Promise<{ ctx: BrowserContext; page: Page }> {
  mkdirSync(STATE_DIR, { recursive: true })
  const ctx = await browser.newContext({ ...CONTEXT_OPTIONS, ...(existsSync(SESSION_FILE) ? { storageState: SESSION_FILE } : {}) })
  const page = await ctx.newPage()
  await page.goto(`${CONSOLE_URL}${path}`, { waitUntil: 'domcontentloaded' })
  // The console is an SPA: an expired or missing session redirects to /login client-side after the first paint, so
  // wait for the app to settle before deciding. Otherwise a failed login shows up later as a misleading "not deployed".
  await page.waitForLoadState('networkidle', { timeout: 15_000 }).catch(() => undefined)
  if (onLogin(page) || (await page.getByRole('heading', { name: 'Sign in' }).isVisible())) {
    await submitLogin(page)
    await ctx.storageState({ path: SESSION_FILE })
    if (path !== '/') await page.goto(`${CONSOLE_URL}${path}`, { waitUntil: 'domcontentloaded' })
  }
  return { ctx, page }
}

export function saveSession(ctx: BrowserContext): Promise<unknown> {
  mkdirSync(STATE_DIR, { recursive: true })
  return ctx.storageState({ path: SESSION_FILE })
}

/** True when `locator` becomes visible within `ms`. */
export const appears = (locator: Locator, ms = 15_000): Promise<boolean> =>
  locator.waitFor({ state: 'visible', timeout: ms }).then(() => true, () => false)

/** Opens the "Confirm it is you" dialog if it shows, then returns the typed-confirmation dialog for `action`. */
export async function confirmAction(page: Page, action: string, target: string): Promise<void> {
  const reauth = page.getByRole('alertdialog', { name: 'Confirm it is you' })
  const confirm = page.getByRole('alertdialog', { name: `${action}?` })
  await expect(reauth.or(confirm)).toBeVisible()
  if (await reauth.isVisible()) {
    await reauth.getByLabel('Password').fill(DEMO_PASSWORD)
    await reauth.getByRole('button', { name: 'Continue' }).click()
    await expect(reauth).toBeHidden()
  }
  await expect(confirm).toBeVisible()
  await confirm.getByLabel(`Type ${target} to confirm`).fill(target)
  await confirm.getByRole('button', { name: action, exact: true }).click()
}
