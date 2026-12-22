import { expect, test } from '@playwright/test';

test.describe('CA Compliance App — Live E2E Across Specs 1–4', () => {
  test('Partner CA login, Spec 1 onboarding, Spec 2 Tally, Spec 3 Review & Queries, Admin Rules, and Spec 4 Reports', async ({ page }) => {
    await page.goto('/');

    // 1. Login as Partner CA
    await page.getByRole('button', { name: 'Partner CA' }).click();
    await page.getByRole('button', { name: 'Sign in' }).click();

    await expect(page.getByRole('heading', { name: /CA Client Risk Overview/i })).toBeVisible({ timeout: 15_000 });
    await expect(page.getByText('Live Queue Connected')).toBeVisible();

    // 2. Spec 1: Onboard a new company through the 2-step branching wizard
    await page.goto('/companies/new');
    await expect(page.getByRole('heading', { name: /Onboard New Company/i })).toBeVisible();

    const uniqueSuffix = String(Date.now()).slice(-4);
    await page.getByPlaceholder('NovaSpark Tech Pvt Ltd').fill(`E2E Tech ${uniqueSuffix} Pvt Ltd`);
    await page.getByPlaceholder('AAACN1234A', { exact: true }).fill(`AAACE${uniqueSuffix}A`);
    await page.getByPlaceholder('finance@company.in').fill(`e2e${uniqueSuffix}@company.in`);
    await page.getByPlaceholder('9820012345').fill('9820012345');
    await page.getByPlaceholder('27AAACN1234A1Z5').fill(`27AAACE${uniqueSuffix}A1Z5`);
    await page.getByPlaceholder('Full Name').fill('Rishabh Sharma');
    await page.getByPlaceholder('DIN (8 digits)').fill('09123456');

    await page.getByRole('button', { name: /Continue to Branching Questions/i }).click();
    await expect(page.getByRole('heading', { name: /Branching Applicability Questionnaire/i })).toBeVisible();

    await page.getByRole('button', { name: /Evaluate Rules & Generate Calendar/i }).click();
    await expect(page).toHaveURL(/\/companies\/[0-9a-f-]+/, { timeout: 15_000 });
    await expect(page.getByRole('heading', { name: new RegExp(`E2E Tech ${uniqueSuffix} Pvt Ltd`) })).toBeVisible();

    // 3. Spec 2: Tally & Forms workspace renders
    await page.goto('/tally-forms');
    await expect(page.getByRole('heading', { name: /Tally/i }).first()).toBeVisible();

    // 4. Spec 3: Review Queue & Client Queries tab
    await page.goto('/review-queue');
    await expect(page.getByRole('heading', { name: /CA Review Task Queue/i })).toBeVisible();
    await page.getByRole('button', { name: /Client Queries/i }).click();
    await expect(page.getByRole('heading', { name: /Client Queries Tracker/i })).toBeVisible();

    // 5. Spec 1/3 Admin: Rules, Extensions & Audit Trail tabs
    await page.goto('/admin');
    await expect(page.getByRole('heading', { name: /Rules, Extensions/i })).toBeVisible();
    await page.getByRole('button', { name: /Applicability Rules/i }).click();
    await expect(page.getByRole('heading', { name: /Deterministic Applicability Rules Catalog/i })).toBeVisible();
    await page.getByRole('button', { name: /Thresholds & Extensions/i }).click();
    await expect(page.getByRole('heading', { name: /Publish Due-Date Extension/i })).toBeVisible();

    // 6. Spec 4: Reporting Dashboards (Monthly MIS + TanStack Table + Export links)
    await page.goto('/reports');
    await expect(page.getByRole('heading', { name: /Reporting Dashboards/i })).toBeVisible();
    await page.getByRole('button', { name: /Monthly MIS/i }).click();
    await expect(page.getByText(/Total Revenue/i).first()).toBeVisible({ timeout: 10_000 });
    await expect(page.getByRole('button', { name: /Export Excel/i })).toBeVisible();
    await expect(page.getByRole('button', { name: /Export PDF/i })).toBeVisible();
  });
});
