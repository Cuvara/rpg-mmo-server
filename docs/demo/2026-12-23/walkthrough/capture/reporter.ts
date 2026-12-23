/**
 * Redacting reporter: one line per test, a count summary, and results.json. Nothing it prints or writes holds the
 * deployment URL, a host name, an IP address, an email address or a token.
 */
import { writeFileSync } from 'node:fs'
import { join } from 'node:path'
import type { FullConfig, FullResult, Reporter, Suite, TestCase, TestResult } from '@playwright/test/reporter'

const ANSI = /\u001b\[[0-9;]*m/g

function hostsFromEnv(): string[] {
  const out: string[] = []
  for (const name of ['DEMO_CONSOLE_URL', 'DEMO_SITE_URL']) {
    const value = (process.env[name] ?? '').trim()
    if (!value) continue
    out.push(value.replace(/\/+$/, ''))
    try { out.push(new URL(value).host, new URL(value).hostname) } catch { /* not a URL: the later patterns still apply */ }
  }
  return out.filter(Boolean).sort((a, b) => b.length - a.length)
}

const escapeRe = (s: string) => s.replace(/[.*+?^${}()|[\]\\]/g, '\\$&')

/** Removes anything that identifies the deployment or the account from a message. */
export function redact(text: string): string {
  let out = text.replace(ANSI, '')
  for (const host of hostsFromEnv()) out = out.replace(new RegExp(escapeRe(host), 'gi'), '<host>')
  for (const secret of [process.env.DEMO_PASSWORD, process.env.DEMO_USER, process.env.DEMO_SIGNUP_EMAIL, process.env.DEMO_SIGNUP_PASSWORD]) {
    if (secret && secret.length >= 3) out = out.replace(new RegExp(escapeRe(secret), 'g'), '<redacted>')
  }
  return out
    .replace(/https?:\/\/[^\s'")>]+/gi, '<url>')
    .replace(/\b\d{1,3}(?:\.\d{1,3}){3}\b(?::\d+)?/g, '<ip>')
    .replace(/[\w.+-]+@[\w-]+(?:\.[\w-]+)+/g, '<email>')
    .replace(/\b[\w-]+(?:\.[\w-]+)*\.(?:sslip\.io|nip\.io|com|io|net|org|dev|app|cloud|xyz)\b/gi, '<host>')
    .replace(/cuvara_[a-z]+_[\w.-]+/gi, '<token>')
    .replace(/\beyJ[\w-]{10,}(?:\.[\w-]+)*/g, '<token>')
}

interface Row { n: number; title: string; status: string; durationMs: number; reason?: string; error?: string }

export default class RedactingReporter implements Reporter {
  private rows: Row[] = []
  private started = Date.now()

  printsToStdio(): boolean { return true }

  onBegin(_config: FullConfig, suite: Suite): void {
    if (!process.env.DEMO_LIST_ONLY) return
    const tests = suite.allTests()
    for (const test of tests) console.log(`  ${test.title}`)
    console.log(`Total: ${tests.length} tests`)
  }

  onTestEnd(test: TestCase, result: TestResult): void {
    const skipNote = test.annotations.find((a) => a.type === 'skip')?.description
    const status = result.status === 'skipped' ? 'skipped' : result.status === 'passed' ? 'passed' : result.status
    const row: Row = { n: this.rows.length + 1, title: test.title, status, durationMs: result.duration }
    if (status === 'skipped') row.reason = redact(skipNote ?? 'skipped')
    if (status !== 'passed' && status !== 'skipped') row.error = redact((result.error?.message ?? result.errors[0]?.message ?? 'failed').split('\n').slice(0, 12).join('\n'))
    this.rows.push(row)
    const mark = status === 'passed' ? 'ok  ' : status === 'skipped' ? 'skip' : 'FAIL'
    console.log(`${mark} ${row.title} (${(row.durationMs / 1000).toFixed(1)}s)`)
    if (row.reason) console.log(`       reason: ${row.reason}`)
    if (row.error) console.log(row.error.split('\n').map((line) => `       ${line}`).join('\n'))
  }

  onEnd(result: FullResult): void {
    if (process.env.DEMO_LIST_ONLY) return
    const count = (s: string) => this.rows.filter((r) => r.status === s).length
    const counts = {
      total: this.rows.length,
      passed: count('passed'),
      failed: this.rows.filter((r) => r.status !== 'passed' && r.status !== 'skipped').length,
      skipped: count('skipped'),
    }
    console.log(`\nSUMMARY passed=${counts.passed} failed=${counts.failed} skipped=${counts.skipped} total=${counts.total} runStatus=${result.status}`)
    try {
      writeFileSync(join(__dirname, 'results.json'), `${JSON.stringify({
        finishedAt: new Date().toISOString(), durationMs: Date.now() - this.started, runStatus: result.status, counts, tests: this.rows,
      }, null, 2)}\n`)
    } catch (error) {
      console.log(`could not write results.json: ${redact(String(error))}`)
    }
  }
}
