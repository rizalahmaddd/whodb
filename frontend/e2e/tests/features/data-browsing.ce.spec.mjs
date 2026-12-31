/*
 * Copyright 2026 Clidey, Inc.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *     http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

import { test, expect } from '../../support/test-fixture.mjs';
import { getDatabaseConfig } from '../../support/database-config.mjs';

const { host, port, user, password, database } = getDatabaseConfig('postgres').connection;
const SCHEMA = 'browse_e2e';

test.describe('Browsing and editing table data', () => {
    const targetDB = process.env.DATABASE;
    test.skip(() => targetDB && targetDB !== 'default' && targetDB !== 'postgres', 'Requires the Postgres server');

    test.beforeEach(async ({ whodb, page }) => {
        await whodb.login('Postgres', host, user, password, database, { Port: String(port) });
        await page.locator('[href="/scratchpad"]').click();
        await whodb.writeCode(0, `DO $$ BEGIN
            DROP SCHEMA IF EXISTS ${SCHEMA} CASCADE; CREATE SCHEMA ${SCHEMA};
            CREATE TYPE ${SCHEMA}.level AS ENUM ('junior', 'senior');
            CREATE TABLE ${SCHEMA}.a_shift (id int PRIMARY KEY, title varchar, level ${SCHEMA}.level, active boolean, day date, starts time, noted timestamp);
            INSERT INTO ${SCHEMA}.a_shift SELECT i, 'shift ' || i, 'junior', true, '2024-03-11', '08:00', '2024-03-11 11:46' FROM generate_series(1, 80) i;
            FOR i IN 1..40 LOOP EXECUTE format('CREATE TABLE ${SCHEMA}.filler_%s (id int)', i); END LOOP;
            END $$`);
        await whodb.runCode(0);
        await page.reload();
        await page.locator('[data-testid="context-schema"]').click();
        await page.locator(`[data-testid="context-option"][data-value="${SCHEMA}"]`).click();
        await whodb.data('a_shift');
    });

    test('scrolls the table list and the rows separately under a fixed header', async ({ page }) => {
        const header = page.locator('[data-testid="column-header-title"]');
        const before = await header.boundingBox();
        await page.locator('[data-testid="schema-viewer"]').hover();
        await page.mouse.wheel(0, 3000);
        await expect(page.locator('[data-testid="schema-viewer"]').getByText('filler_39', { exact: true })).toBeInViewport();
        expect((await header.boundingBox()).y).toBe(before.y);

        await page.locator('[data-row-idx="2"]').hover();
        await page.mouse.wheel(0, 1500);
        await expect(page.locator('[data-row-idx="2"]')).not.toBeInViewport();
        await expect.poll(async () => (await header.boundingBox()).y).toBeCloseTo(before.y, 0);

        await expect(header.locator('.ce-column-type')).toHaveText('varchar');
        const name = await header.getByText('title').first().boundingBox();
        expect((await header.locator('.ce-column-type').boundingBox()).y).toBeGreaterThanOrEqual(name.y + name.height - 1);
    });

    test('leaves the sort order behind when another table opens', async ({ page }) => {
        const requests = [];
        page.on('request', request => {
            const body = request.url().endsWith('/api/query') ? request.postDataJSON() : null;
            if (body?.operationName === 'GetStorageUnitRows') requests.push(body.variables);
        });
        const header = page.locator('[data-testid="column-header-title"]');
        await header.click();
        await expect.poll(() => requests.at(-1)?.sort?.[0]).toMatchObject({ Column: 'title', Direction: 'ASC' });
        await header.click();
        await expect.poll(() => requests.at(-1)?.sort?.[0]).toMatchObject({ Column: 'title', Direction: 'DESC' });
        await expect(page.locator('[data-row-idx="0"]')).toContainText('shift 9');
        await header.click();
        await expect(page.locator('[data-row-idx="0"]')).toContainText('shift 1');
        await header.click();
        await expect.poll(() => requests.at(-1)?.sort?.length).toBe(1);

        requests.length = 0;
        await page.locator('[data-testid="schema-viewer"]').getByText('filler_1', { exact: true }).click();
        await expect(page.locator('[data-testid="column-header-id"]')).toBeVisible();
        await expect(header).toHaveCount(0);
        expect(requests.length).toBeGreaterThan(0);
        expect(requests.filter(request => request.sort?.length || request.pageOffset)).toEqual([]);
    });

    test('offers pickers that fit the column type and saves their values', async ({ page }) => {
        await page.locator('[data-row-idx="0"] td').nth(2).click({ button: 'right' });
        await page.locator('[data-testid="context-menu-edit-row"]').click();
        const field = index => page.locator(`[data-testid="editable-field-${index}"]`);
        const openPicker = async index => { await field(index).locator('xpath=..').locator('[data-testid="value-picker"]').click(); };

        await expect(field(4)).toHaveValue('2024-03-11');
        await openPicker(4);
        await page.locator('[data-date="2024-03-20"]').click();
        await expect(field(4)).toHaveValue('2024-03-20');
        await openPicker(5);
        await page.locator('[data-state="open"] [data-testid="picker-time"]').fill('09:30:00');
        await page.keyboard.press('Escape');
        await openPicker(6);
        await page.locator('[data-date="2024-03-25"]').click();
        await page.locator('[data-state="open"] [data-testid="picker-time"]').fill('10:15:00');
        await page.keyboard.press('Escape');
        await openPicker(2);
        await page.locator('[data-testid="option-picker"]').getByText('senior').click();
        await openPicker(3);
        await page.locator('[data-testid="option-picker"]').getByText('false').click();
        await field(1).fill('free text');
        await page.locator('[data-testid="update-button"]').click();

        const row = page.locator('[data-row-idx]').filter({ hasText: 'free text' });
        await expect(row).toHaveCount(1);
        await expect(row).toHaveAttribute('data-row-idx', '0');
        for (const value of ['senior', 'false', '2024-03-20', '09:30:00', '2024-03-25T10:15:00Z']) await expect(row).toContainText(value);
        await expect(row).not.toContainText('T00:00:00Z');
    });

    test('switches the schema and the database from the header', async ({ page }) => {
        await page.locator('[data-testid="context-schema"]').click();
        await page.locator('[data-testid="context-option"][data-value="test_schema"]').click();
        await expect(page.locator('[data-testid="storage-unit-name"]').filter({ hasText: /^users$/ })).toBeVisible();
        await page.locator('[href="/graph"]').click();
        await expect(page.locator('[data-testid="context-schema"]')).toContainText('test_schema');
        await page.locator('[data-testid="context-database"]').click();
        await page.locator('[data-testid="context-option"][data-value="postgres"]').click();
        await expect(page.locator('[data-testid="context-database"]')).toContainText('postgres');
    });
});
