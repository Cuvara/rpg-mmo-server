/**
 * Owner-demo walkthrough capture. One test per step, each saving ../screenshots/NN-<step>.png (full page, masked).
 * Modelled on the StudioHub journeys n-signup-reset, b-auth, r-create-stack, v-stack-logs, w-stack-metrics,
 * l-hosting-deploy and x-agent-tokens, but it drives a LIVE deployment (DEMO_CONSOLE_URL / DEMO_SITE_URL) and never
 * asserts on fake-platform internals. A step whose page or feature is not deployed is skipped with a reason, never faked.
 * Steps are independent: one failure does not skip the next, and the shared login is cached outside the repo.
 */
import { randomBytes } from 'node:crypto'
import { rmSync } from 'node:fs'
import { expect, test as base, type APIRequestContext, type Page } from '@playwright/test'
import {
  CONSOLE_URL, DEMO_PASSWORD, DEMO_USER, HOSTING_STACK_PATH, PROVISION_TIMEOUT_MS, RUN_RELEASE, RUN_ROLLBACK,
  SIGNUP_EMAIL, SIGNUP_PASSWORD, SITE_URL, STACK_NAME_ENV, STACK_TIER, CONTEXT_OPTIONS,
  appears, authedPage, capture, confirmAction, randomId, readMemo, redactDomText, saveSession, shotPath, submitLogin, writeMemo,
} from './lib'

const test = base.extend<{ authed: Page }>({
  authed: async ({ browser }, use) => {
    const { ctx, page } = await authedPage(browser)
    try { await use(page) } finally { await ctx.close() }
  },
})

test.describe.configure({ mode: 'default' })

test.beforeEach(({}, testInfo) => {
  // A failed step must not leave the previous run's picture behind.
  rmSync(shotPath(testInfo.title), { force: true })
})

const note = (description: string) => test.info().annotations.push({ type: 'note', description })

function requireConsole(): void {
  test.skip(!CONSOLE_URL, 'DEMO_CONSOLE_URL is not set')
}

/** Skips the test unless the public site answers. */
async function requireSite(request: APIRequestContext): Promise<void> {
  test.skip(!SITE_URL, 'DEMO_SITE_URL is not set: the public site is not part of this run')
  const reachable = await request.get(`${SITE_URL}/`, { timeout: 20_000, failOnStatusCode: false }).then((r) => r.status() < 500, () => false)
  test.skip(!reachable, 'public site not reachable')
}

/** Opens a site page and skips when it answers an HTTP error (the page is not deployed). */
async function openSitePage(page: Page, path: string): Promise<void> {
  const response = await page.goto(`${SITE_URL}${path}`, { waitUntil: 'domcontentloaded' })
  test.skip(!response || response.status() >= 400, `${path} answers HTTP ${response?.status() ?? 'no response'}: not deployed`)
}

/** Href of the demo stack in the console list: DEMO_STACK_NAME, else the stack step 03 created, else the first one. */
async function stackHref(page: Page): Promise<string> {
  await page.goto(`${CONSOLE_URL}/stacks`, { waitUntil: 'domcontentloaded' })
  await page.waitForLoadState('networkidle', { timeout: 15_000 }).catch(() => undefined)
  const links = await page.locator('a[href]').evaluateAll((anchors) =>
    anchors.map((a) => ({ href: a.getAttribute('href') ?? '', text: (a.textContent ?? '').trim() })))
  const stacks = links.filter((l) => /^\/stacks\/[^/]+\/[^/?#]+\/?$/.test(l.href))
  test.skip(stacks.length === 0, 'the demo account has no stack to show')
  const wanted = STACK_NAME_ENV || readMemo().stackName
  return (stacks.find((l) => wanted && l.text === wanted) ?? stacks[0]!).href.replace(/\/$/, '')
}

// ---------------------------------------------------------------------------------------------------------------------
// 01 signup (public site)
// ---------------------------------------------------------------------------------------------------------------------

test('01-signup', async ({ page, request }) => {
  test.skip(!SIGNUP_EMAIL, 'DEMO_SIGNUP_EMAIL is not set: no fresh address for a signup')
  await requireSite(request)
  await openSitePage(page, '/signup')
  const form = page.getByTestId('signup-form')
  test.skip(!(await appears(form)), '/signup has no signup form: signup not deployed')
  const suffix = randomId()
  await form.getByLabel('Email', { exact: true }).fill(SIGNUP_EMAIL)
  await form.getByLabel('Username', { exact: true }).fill(`demo.${suffix}`)
  await form.getByLabel('Display name', { exact: true }).fill('Demo owner')
  await form.getByLabel('Organization name', { exact: true }).fill(`Demo ${suffix}`)
  await form.getByLabel('Password', { exact: true }).fill(SIGNUP_PASSWORD || `${randomBytes(12).toString('base64url')}-Aa1!`)
  await expect(form.locator('[name="website"]')).toHaveValue('')
  await form.getByRole('checkbox', { name: /I accept/ }).check()
  await form.getByRole('button', { name: 'Create account' }).click()
  await expect(page.getByTestId('signup-result')).toHaveText('Check your inbox for the next step.')
  note('A real unverified account was created for the signup address; the mail link is not followed.')
  await capture(page, '01-signup')
})

// ---------------------------------------------------------------------------------------------------------------------
// 02 login (console)
// ---------------------------------------------------------------------------------------------------------------------

test('02-login', async ({ browser }) => {
  requireConsole()
  const ctx = await browser.newContext(CONTEXT_OPTIONS)
  try {
    const page = await ctx.newPage()
    await page.goto(`${CONSOLE_URL}/login`, { waitUntil: 'domcontentloaded' })
    await submitLogin(page)
    await saveSession(ctx)
    await expect(page.getByRole('button', { name: /^Account menu for / }).or(page.getByRole('button', { name: 'Sign out' }))).toBeVisible()
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await capture(page, '02-login')
  } finally { await ctx.close() }
})

// ---------------------------------------------------------------------------------------------------------------------
// 03-06 stack (console)
// ---------------------------------------------------------------------------------------------------------------------

test('03-stack-create', async ({ authed: page }) => {
  test.setTimeout(300_000)
  requireConsole()
  await page.goto(`${CONSOLE_URL}/stacks/new`, { waitUntil: 'domcontentloaded' })
  const heading = page.getByRole('heading', { name: 'Create stack', exact: true })
  test.skip(!(await appears(heading, 20_000)), '/stacks/new has no Create stack page: stack creation not deployed')
  const refusal = page.getByRole('region', { name: 'Stack creation unavailable' })
  if (await appears(refusal, 3_000)) {
    await capture(page, '03-stack-create')
    test.skip(true, 'stack creation is refused for the demo account (no active plan); the refusal page is captured')
  }
  await page.getByRole('radio', { name: new RegExp(STACK_TIER, 'i') }).check()
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  const stackName = STACK_NAME_ENV || `Demo stack ${randomId()}`
  await page.getByLabel('Stack name', { exact: true }).fill(stackName)
  await page.getByRole('button', { name: 'Continue', exact: true }).click()
  const review = page.getByRole('region', { name: 'Review stack', exact: true })
  await expect(review).toContainText(stackName)
  await capture(page, '03-stack-create')
  const created = page.waitForResponse((r) => /\/capabilities\/.*customer\.stack\.create$/.test(new URL(r.url()).pathname) && r.request().method() === 'POST')
  await page.getByRole('button', { name: 'Create stack', exact: true }).click()
  expect((await created).status(), 'create stack answered').toBe(200)
  await expect(page).toHaveURL(/\/stacks\/[^/]+\/[^/?#]+\/?$/)
  writeMemo({ stackName })
})

test('04-stack-status', async ({ authed: page }) => {
  test.setTimeout(PROVISION_TIMEOUT_MS + 90_000)
  requireConsole()
  await page.goto(`${CONSOLE_URL}${await stackHref(page)}`, { waitUntil: 'domcontentloaded' })
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
  const status = page.locator('dt').filter({ hasText: /^Status$/ }).locator('+ dd')
  await expect(status).toBeVisible()
  const running = await expect(status).toHaveText('running', { timeout: PROVISION_TIMEOUT_MS }).then(() => true, () => false)
  await capture(page, '04-stack-status')
  expect(running, 'the stack reached status running').toBe(true)
})

test('05-stack-logs', async ({ authed: page }) => {
  requireConsole()
  await page.goto(`${CONSOLE_URL}${await stackHref(page)}/logs`, { waitUntil: 'domcontentloaded' })
  const heading = page.getByRole('heading', { name: 'Stack logs', exact: true })
  test.skip(!(await appears(heading, 20_000)), 'stack logs page not deployed')
  await expect(page.getByRole('log', { name: 'Stack log lines' })).toBeVisible()
  await page.getByRole('button', { name: 'Refresh', exact: true }).click().catch(() => undefined)
  await capture(page, '05-stack-logs')
})

test('06-stack-metrics', async ({ authed: page }) => {
  requireConsole()
  await page.goto(`${CONSOLE_URL}${await stackHref(page)}/metrics`, { waitUntil: 'domcontentloaded' })
  const heading = page.getByRole('heading', { name: 'Stack metrics', exact: true })
  test.skip(!(await appears(heading, 20_000)), 'stack metrics page not deployed')
  for (const name of ['Players online', 'Tick time', 'Errors', 'Egress']) {
    await expect(page.getByRole('heading', { name, exact: true })).toBeVisible()
  }
  await expect(page.getByRole('figure', { name: 'Players online (players)' })).toBeVisible()
  await capture(page, '06-stack-metrics')
})

// ---------------------------------------------------------------------------------------------------------------------
// 07-08 release and rollback (operator hosting console: integrations/hosting/<tenant>/<stack>)
// Read-only by default: the typed-confirmation preview sends nothing to the platform. Set DEMO_RUN_RELEASE=1 /
// DEMO_RUN_ROLLBACK=1 to send the real, idempotent write.
// ---------------------------------------------------------------------------------------------------------------------

function hostingPaths(): { stack: string; deploy: string; stackId: string } {
  test.skip(!HOSTING_STACK_PATH, 'release and rollback live in the operator hosting console; DEMO_HOSTING_STACK_PATH (integrations/hosting/<tenant>/<stack>) is not set')
  const stack = HOSTING_STACK_PATH.startsWith('/') ? HOSTING_STACK_PATH : `/${HOSTING_STACK_PATH}`
  const parts = stack.split('/')
  return { stack, deploy: `${parts.slice(0, -1).join('/')}/deploy`, stackId: parts.at(-1)! }
}

test('07-release', async ({ authed: page }) => {
  test.setTimeout(240_000)
  requireConsole()
  const { deploy, stackId } = hostingPaths()
  await page.goto(`${CONSOLE_URL}${deploy}`, { waitUntil: 'domcontentloaded' })
  const populated = page.getByTestId('hosting-state-populated')
  test.skip(!(await appears(populated, 25_000)), 'the deploy page is not available for this account (hosting console not deployed or no builds)')
  const builds = page.getByRole('button', { name: /^Open build / })
  test.skip((await builds.count()) === 0, 'no build to release')
  await builds.first().click()
  const detail = page.getByTestId('deploy-build-detail')
  await expect(detail).toBeVisible()
  const promote = detail.getByRole('region', { name: 'Promote to a stack' })
  test.skip(!(await appears(promote, 10_000)), 'the first build is not promotable (not succeeded)')
  await promote.getByRole('button', { name: 'Preview promote', exact: true }).click()
  await confirmAction(page, 'Preview promote', stackId)
  await expect(promote.getByRole('region', { name: 'Dry run request' })).toBeVisible()
  if (RUN_RELEASE) {
    await promote.getByRole('button', { name: 'Promote build', exact: true }).click()
    await confirmAction(page, 'Promote build', stackId)
    await expect(promote.getByRole('region', { name: 'Operation' })).toBeVisible()
    note('DEMO_RUN_RELEASE=1: a real release was sent.')
  } else {
    note('Read-only: the dry-run preview was shown, no release was sent.')
  }
  await capture(page, '07-release')
})

test('08-rollback', async ({ authed: page }) => {
  test.setTimeout(240_000)
  requireConsole()
  const { stack, stackId } = hostingPaths()
  await page.goto(`${CONSOLE_URL}${stack}`, { waitUntil: 'domcontentloaded' })
  const section = page.getByRole('region', { name: 'Game logic' })
  test.skip(!(await appears(section, 25_000)), 'the stack page has no Game logic section for this account')
  await expect(section.getByRole('table', { name: 'Release history' })).toBeVisible()
  await section.getByRole('button', { name: 'Preview rollback', exact: true }).click()
  await confirmAction(page, 'Preview rollback', stackId)
  await expect(section.getByRole('region', { name: 'Dry run request' })).toBeVisible()
  if (RUN_ROLLBACK) {
    await section.getByRole('button', { name: 'Roll back stack', exact: true }).click()
    await confirmAction(page, 'Roll back stack', stackId)
    await expect(section.getByRole('region', { name: 'Operation' })).toBeVisible()
    note('DEMO_RUN_ROLLBACK=1: a real rollback was sent.')
  } else {
    note('Read-only: the dry-run preview was shown, no rollback was sent.')
  }
  await capture(page, '08-rollback')
})

// ---------------------------------------------------------------------------------------------------------------------
// 09-10 agent tokens (console). The one-time secret is masked and never read, logged or stored.
// ---------------------------------------------------------------------------------------------------------------------

async function openAgentTokens(page: Page): Promise<void> {
  await page.goto(`${CONSOLE_URL}/agent-tokens`, { waitUntil: 'domcontentloaded' })
  test.skip(!(await appears(page.getByRole('heading', { name: 'Agent tokens', exact: true }), 20_000)), 'agent tokens page not deployed')
}

test('09-agent-tokens-issue', async ({ authed: page }) => {
  requireConsole()
  await openAgentTokens(page)
  const form = page.getByRole('form', { name: 'Create agent token' })
  await expect(form).toBeVisible()
  const tokenName = `Demo walkthrough ${randomId()}`
  await form.getByLabel('Name').fill(tokenName)
  const days = form.getByLabel('Expires after (days)')
  if (await days.count()) await days.fill('7')
  await form.getByRole('button', { name: 'Create token', exact: true }).click()
  const reauth = page.getByRole('alertdialog', { name: 'Confirm it is you' })
  const created = page.getByRole('alertdialog', { name: 'Agent token created' })
  await expect(reauth.or(created)).toBeVisible()
  if (await reauth.isVisible()) {
    await reauth.getByLabel('Password').fill(DEMO_PASSWORD)
    await reauth.getByRole('button', { name: 'Continue' }).click()
    await expect(created).toBeVisible()
  }
  writeMemo({ tokenName })
  await expect(created.getByTestId('new-agent-token')).toBeVisible()
  await capture(page, '09-agent-tokens-issue', [created.getByTestId('new-agent-token')])
  await created.getByRole('button', { name: 'I have stored it', exact: true }).click()
  await expect(created).toHaveCount(0)
  note('A real agent token (preset agent-read, 7 days) was issued; its secret was masked and discarded. Revoke it from the list if the demo account must stay clean.')
})

test('10-agent-tokens-list', async ({ authed: page }) => {
  requireConsole()
  await openAgentTokens(page)
  const tokenName = readMemo().tokenName
  if (tokenName) await expect(page.getByRole('row').filter({ hasText: tokenName })).toBeVisible()
  else test.skip((await page.getByRole('row').count()) < 2, 'no agent token exists and step 09 did not run')
  await capture(page, '10-agent-tokens-list')
})

// ---------------------------------------------------------------------------------------------------------------------
// 11-15 public site: legal drafts, docs, llms.txt
// ---------------------------------------------------------------------------------------------------------------------

for (const [step, path] of [['11-terms', '/terms'], ['12-privacy', '/privacy'], ['13-dpa', '/dpa']] as const) {
  test(step, async ({ page, request }) => {
    await requireSite(request)
    await openSitePage(page, path)
    await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
    await capture(page, step)
  })
}

test('14-docs-ai-agents', async ({ page, request }) => {
  await requireSite(request)
  await openSitePage(page, '/docs/ai-agents')
  await expect(page.getByRole('heading', { level: 1 })).toBeVisible()
  await capture(page, '14-docs-ai-agents')
})

test('15-llms-txt', async ({ page, request }) => {
  await requireSite(request)
  const response = await page.goto(`${SITE_URL}/llms.txt`, { waitUntil: 'domcontentloaded' })
  test.skip(!response || response.status() >= 400, `/llms.txt answers HTTP ${response?.status() ?? 'no response'}: not deployed`)
  await expect(page.locator('body')).not.toBeEmpty()
  // A plain-text page is one text node, so a mask would hide all of it: redact the sensitive substrings in the live DOM.
  await redactDomText(page)
  note('Hosts, URLs, emails and tokens in the text were replaced by block characters before the screenshot.')
  await capture(page, '15-llms-txt')
})
