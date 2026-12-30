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
import { addSecondServer, FIRST_PORT, profileButton, SECOND_PORT, switchTo } from '../../support/helpers/second-server.mjs';

const { host, user, password, database } = getDatabaseConfig('postgres').connection;
const SCHEMA = 'sync_e2e';

/** Runs one statement in the scratchpad on the tab's connection. */
async function runSql(whodb, page, sql) {
    await page.locator('[href="/scratchpad"]').click();
    await whodb.writeCode(0, sql);
    await whodb.runCode(0);
}

const block = statements => `DO $$ BEGIN ${statements} END $$`;
const customers = `DROP SCHEMA IF EXISTS ${SCHEMA} CASCADE; CREATE SCHEMA ${SCHEMA}; CREATE TABLE ${SCHEMA}.customer (id int PRIMARY KEY, name text, email text);`;

async function pick(page, testId, text) {
    await page.locator(`[data-testid="${testId}"]`).click();
    await page.locator('[role="option"]').filter({ hasText: text }).first().click();
}

async function openSync(page) {
    await page.locator('[href="/sync"]').click();
    await pick(page, 'sync-source-connection', FIRST_PORT);
    await pick(page, 'sync-target-connection', SECOND_PORT);
    await expect(page.locator('[data-testid="sync-target-database"]')).toContainText(database);
}

const jobStatus = page => page.locator('[data-testid="sync-job-status"]');

test.describe('Sync between two Postgres servers', () => {
    const targetDB = process.env.DATABASE;
    test.skip(() => targetDB && targetDB !== 'default' && targetDB !== 'postgres', 'Requires the Postgres servers');

    test.beforeEach(async ({ whodb, page }) => {
        await whodb.login('Postgres', host, user, password, database, { Port: FIRST_PORT });
        await expect(profileButton(page)).toBeVisible();
        await runSql(whodb, page, block(`${customers}
            CREATE TABLE ${SCHEMA}.invoice (id int PRIMARY KEY, customer_id int REFERENCES ${SCHEMA}.customer);
            CREATE VIEW ${SCHEMA}.names AS SELECT name FROM ${SCHEMA}.customer;
            INSERT INTO ${SCHEMA}.customer SELECT i, 'name ' || i, 'mail' || i || '@real.test' FROM generate_series(1, 20) i;
            INSERT INTO ${SCHEMA}.invoice SELECT i, 1 + i % 20 FROM generate_series(1, 30) i;`));
        await addSecondServer(page);
        await runSql(whodb, page, block(`${customers}
            CREATE TABLE ${SCHEMA}.obsolete (id int);
            INSERT INTO ${SCHEMA}.customer SELECT i, 'name ' || i, 'mail' || i || '@real.test' FROM generate_series(1, 10) i;
            INSERT INTO ${SCHEMA}.customer VALUES (99, 'extra', 'x'); UPDATE ${SCHEMA}.customer SET name = 'old' WHERE id = 3;`));
    });

    test('previews and applies structure differences', async ({ page }) => {
        await openSync(page);
        await page.locator('[data-testid="sync-compare-structure"]').click();
        const differences = page.locator('[data-testid="sync-difference"]');
        await expect(differences.first()).toBeVisible();
        const selectAll = page.locator('[data-testid="sync-select-all"]');
        // Dropping is not selected by default, so the first click completes the selection.
        await selectAll.click();
        await selectAll.click();
        await page.getByPlaceholder('Search objects').fill(SCHEMA);
        await selectAll.click();
        await page.locator('[data-testid="sync-preview-structure"]').click();

        const plan = page.locator('[data-testid="sync-plan"]');
        await expect(plan).toContainText('CREATE OR REPLACE VIEW');
        await expect(plan).toContainText('DROP TABLE');
        const run = page.locator('[data-testid="sync-plan-run"]');
        await expect(run).toBeDisabled();
        await page.locator('[data-testid="sync-plan-confirmation"]').fill(database);
        await run.click();
        await expect(jobStatus(page)).toHaveAttribute('data-status', 'DONE');

        await page.locator('[data-testid="sync-back"]').click();
        await page.locator('[data-testid="sync-compare-structure"]').click();
        await expect(page.locator('[data-testid="sync-differences"], [data-testid="sync-structure-same"]')).toBeVisible();
        await expect(differences.filter({ hasText: SCHEMA })).toHaveCount(0);
    });

    test('compares rows, writes them, and copies a missing table', async ({ page }) => {
        await openSync(page);
        await page.locator('[data-testid="sync-tab-data"]').click();
        await page.locator('[data-testid="sync-search-tables"]').fill(SCHEMA);
        const row = name => page.locator(`[data-testid="sync-table"][data-table="${SCHEMA}.${name}"]`);
        await row('customer').getByRole('checkbox').click();
        await page.locator('[data-testid="sync-compare-data"]').click();
        await expect(jobStatus(page)).toHaveAttribute('data-status', 'READY');

        await page.locator('[data-testid="sync-view-rows"]').click();
        await expect(page.locator('[data-testid="sync-row"]')).toHaveCount(12);
        await expect(page.locator('[data-testid="sync-rows"]')).toContainText('old → name 3');
        await page.keyboard.press('Escape');

        await page.locator('[data-testid="sync-write-update"]').click();
        await page.locator('[data-testid="sync-write-delete"]').click();
        const write = page.locator('[data-testid="sync-write-run"]');
        await expect(write).toBeDisabled();
        await page.locator('[data-testid="sync-write-confirmation"]').fill(database);
        await write.click();
        await expect(jobStatus(page)).toHaveAttribute('data-status', 'DONE');
        await expect(page.locator('[data-testid="sync-job-table"]')).toContainText('10 added, 1 updated, 1 deleted');
        await expect(page.locator('[data-testid="sync-job-table"]')).toContainText('whodb_backup');

        await page.locator('[data-testid="sync-back"]').click();
        await page.locator('[data-testid="sync-search-tables"]').fill(SCHEMA);
        if (await row('customer').getByRole('checkbox').isChecked()) await row('customer').getByRole('checkbox').click();
        await row('invoice').getByRole('checkbox').click();
        await page.locator('[data-testid="sync-copy-tables"]').click();
        await expect(page.locator('[data-testid="sync-plan"]')).toContainText('CREATE TABLE');
        await page.locator('[data-testid="sync-plan-run"]').click();
        await expect(jobStatus(page)).toHaveAttribute('data-status', 'DONE');

        await page.locator('[data-testid="sync-back"]').click();
        await page.locator('[data-testid="sync-tab-query"]').click();
        await page.locator('[data-testid="sync-query"]').fill(`SELECT i.id, c.name, c.email FROM ${SCHEMA}.invoice i JOIN ${SCHEMA}.customer c ON c.id = i.customer_id`);
        await page.locator('[data-testid="sync-query-run"]').click();
        const target = page.locator('[data-testid="sync-query-target"]');
        await expect(target.locator('tbody tr')).toHaveCount(30);
        await expect(target.locator('[data-unmatched="true"]')).toHaveCount(0);

        await page.locator('[data-testid="sync-query"]').fill("COPY (SELECT 1) TO PROGRAM 'true'");
        await page.locator('[data-testid="sync-query-run"]').click();
        await expect(page.locator('[data-testid="sync-error"]')).toContainText('read-only');
    });

    test('a locked connection cannot be written to', async ({ whodb, page }) => {
        await profileButton(page).click();
        await page.locator('[data-testid="toggle-read-only"]').click();
        await runSql(whodb, page, `DELETE FROM ${SCHEMA}.customer`);
        await expect(page.locator('[data-testid="cell-error"]').first()).toBeVisible();

        await runSql(whodb, page, `SELECT upper(c.name) FROM ${SCHEMA}.customer c WHERE c.id = 99`);
        expect((await whodb.getCellQueryOutput(0)).rows[0]).toContain('EXTRA');

        await openSync(page);
        await expect(page.locator('[data-testid="sync-target-locked"]')).toBeVisible();
        await page.locator('[data-testid="sync-tab-data"]').click();
        await page.locator('[data-testid="sync-search-tables"]').fill(`${SCHEMA}.customer`);
        await page.locator('[data-testid="sync-table"]').getByRole('checkbox').click();
        await page.locator('[data-testid="sync-compare-data"]').click();
        await expect(jobStatus(page)).toHaveAttribute('data-status', 'READY');
        await expect(page.locator('[data-testid="sync-write-run"]')).toBeDisabled();

        await switchTo(page, SECOND_PORT);
        await profileButton(page).click();
        await page.locator('[data-testid="toggle-read-only"]').click();
        await runSql(whodb, page, `SELECT count(*) FROM ${SCHEMA}.customer`);
        const { rows } = await whodb.getCellQueryOutput(0);
        expect(rows[0]).toContain('11');
    });
});
