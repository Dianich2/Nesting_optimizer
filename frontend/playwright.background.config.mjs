import { defineConfig } from '@playwright/test'
import standard from './playwright.config.mjs'

export default defineConfig({
    ...standard,
    testIgnore: [],
    testMatch: 'background-nesting.spec.mjs',
})
