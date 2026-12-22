import { expect, test } from '@playwright/test';

test.describe('Phase 0 Shared Foundation Smoke Flow', () => {
  test('Partner CA login, FY dual-form switcher, live SSE, and server RBAC check', async ({ page }) => {
    await page.goto('/');

    // Fill seeded Partner CA credentials and submit
    await page.getByRole('button', { name: 'Partner CA' }).click();
    await page.getByRole('button', { name: 'Sign in' }).click();

    await expect(page.getByText('Client Overview')).toBeVisible();
    await expect(page.getByText('Live Queue Connected')).toBeVisible();

    // Verify FY 2026-27 defaults to new Income Tax Act 2025 form labels
    await expect(page.getByText('Form 140')).toBeVisible();

    // Switch to FY 2025-26 and verify old 1961 Act form labels
    await page.locator('#fy-select').selectOption('2025-26');
    await expect(page.getByText('Form 26Q')).toBeVisible();

    // Verify server CA approval guard allows Partner CA
    await page.getByRole('button', { name: /Verify CA Approval Guard/i }).click();
    await expect(page.getByTestId('rbac-result')).toContainText('Allowed (200 OK)');

    // Sign out and verify Trainee is blocked by server RBAC
    await page.getByRole('button', { name: 'Sign out' }).click();
    await page.getByRole('button', { name: 'Trainee' }).click();
    await page.getByRole('button', { name: 'Sign in' }).click();

    await page.getByRole('button', { name: /Verify CA Approval Guard/i }).click();
    await expect(page.getByTestId('rbac-result')).toContainText('Blocked by server RBAC');
  });
});
