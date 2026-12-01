import { defineConfig } from '@playwright/test'
const baseURL = process.env.NESTING_DOCKER_URL
if (!baseURL || !/^http:\/\/(localhost|127\.0\.0\.1):\d+$/.test(baseURL))
    throw new Error('Set NESTING_DOCKER_URL to the explicitly isolated loopback UI URL')
if (process.env.NESTING_API_TARGET !== baseURL)
    throw new Error('NESTING_API_TARGET must equal the isolated NESTING_DOCKER_URL')
export default defineConfig({
    testDir: './e2e', testMatch: 'docker.spec.mjs', timeout: 120_000,
    workers: 1, retries: 0, expect: { timeout: 10_000 },
    use: { baseURL, launchOptions: { executablePath: process.env.E2E_CHROME || undefined },
        actionTimeout: 10_000, trace: 'off', screenshot: 'only-on-failure', viewport: { width: 1440, height: 1000 } },
})
