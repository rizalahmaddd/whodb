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

import { readFile } from 'node:fs/promises';
import { test, expect } from '../../support/test-fixture.mjs';
import { getDatabaseConfig } from '../../support/database-config.mjs';
import { addSecondServer, FIRST_PORT, profileButton, SECOND_PORT } from '../../support/helpers/second-server.mjs';

const { host, user, password, database } = getDatabaseConfig('postgres').connection;
const PREFIX = 'tools_e2e_';
const SHOP = `${PREFIX}shop`;
const COPY = `${PREFIX}copy`;
const ROLE = `${PREFIX}reader`;

const id = (page, name) => page.locator(`[data-testid="${name}"]`);
const status = page => id(page, 'task-status').first();

async function open(page, path) {
    await page.locator(`[data-testid="sidebar-tools"] [href="${path}"]`).click();
}

async function pick(page, testId, text) {
    await id(page, testId).click();
    await page.locator('[role="option"]').filter({ hasText: text }).first().click();
}

/** Ticks exactly these databases of the visible list. */
async function choose(page, ...names) {
    for (const name of names) {
        await page.locator(`[data-testid="tool-database-row"][data-database="${name}"]`).getByRole('checkbox').click();
    }
}

/** Waits for the open task and expects it to end this way. */
async function finished(page, expected = 'DONE') {
    await expect(id(page, 'task')).toBeVisible();
    await expect(status(page)).not.toHaveAttribute('data-status', 'RUNNING', { timeout: 60_000 });
    await expect(status(page)).toHaveAttribute('data-status', expected);
}

/** Runs SQL in one database of the tab's connection, each statement on its own. */
async function runSql(page, name, sql) {
    await open(page, '/tools/run-sql');
    await choose(page, name);
    await id(page, 'script-sql').fill(sql);
    await id(page, 'script-mode-SEPARATE').click();
    await id(page, 'script-run').click();
    await finished(page);
    await open(page, '/tools');
    await expect(id(page, 'tools-page')).toBeVisible();
}

const dropAll = names => names.map(name => `DROP DATABASE IF EXISTS ${name} WITH (FORCE)`).join('; ');
const shop = `CREATE TABLE customer (id int PRIMARY KEY, name text);
    CREATE TABLE invoice (id int PRIMARY KEY, customer_id int REFERENCES customer);
    INSERT INTO customer SELECT i, 'name ' || i FROM generate_series(1, 20) i; INSERT INTO invoice SELECT i, 1 + i % 20 FROM generate_series(1, 2000) i; ANALYZE`;

test.describe('Server tools', () => {
    const targetDB = process.env.DATABASE;
    test.skip(() => targetDB && targetDB !== 'default' && targetDB !== 'postgres', 'Requires the Postgres servers');

    test.beforeEach(async ({ whodb, page }) => {
        await whodb.login('Postgres', host, user, password, database, { Port: FIRST_PORT });
        await expect(profileButton(page)).toBeVisible();
        await runSql(page, database, `${dropAll([SHOP, COPY, `${PREFIX}restored`])}; CREATE DATABASE ${SHOP}`);
        await runSql(page, SHOP, shop);
    });

    test('lists the tools in the sidebar', async ({ page }) => {
        await id(page, 'sidebar-tools').getByRole('link', { name: 'Tools', exact: true }).click();
        await expect(id(page, 'tools-page').getByRole('link')).toHaveCount(10);
        await id(page, 'sidebar-tools-toggle').click();
        await expect(page.locator('[data-testid="sidebar-tools"] [href="/sync"]')).toHaveCount(0);
        await page.reload();
        await expect(id(page, 'tools-page')).toBeVisible();
        await expect(page.locator('[data-testid="sidebar-tools"] [href="/sync"]')).toHaveCount(0);
        await id(page, 'sidebar-tools-toggle').click();
        await open(page, '/tools/health');
        await expect(id(page, 'tool-health')).toBeVisible();
    });

    test('backs up, downloads, uploads, and restores', async ({ page }) => {
        await open(page, '/tools/backup');
        await choose(page, SHOP);
        await id(page, 'backup-run').click();
        await finished(page);
        const downloading = page.waitForEvent('download');
        await id(page, 'task-download').click();
        const download = await downloading;
        expect(download.suggestedFilename()).toMatch(new RegExp(`^${SHOP}-.*\\.dump$`));
        const file = await readFile(await download.path());
        expect(file.subarray(0, 5).toString()).toBe('PGDMP');

        await id(page, 'task-back').click();
        const uploads = page.locator('[data-testid="backup"][data-database="mine"]');
        const before = await uploads.count();
        await id(page, 'backup-file').setInputFiles({ name: 'mine.dump', mimeType: 'application/octet-stream', buffer: file });
        await expect(uploads).toHaveCount(before + 1);
        await id(page, 'backup-search').fill('MINE');
        await expect(page.locator(`[data-testid="backup"][data-database="${SHOP}"]`)).toHaveCount(0);
        await expect(id(page, 'backup-total')).toContainText(`${before + 1} backup`);
        await uploads.first().locator('[data-testid="backup-restore"]').click();
        await id(page, 'restore-name').fill(`${PREFIX}restored`);
        await id(page, 'restore-run').click();
        await finished(page);
        await id(page, 'task-back').click();
        await expect(page.locator(`[data-testid="tool-database-row"][data-database="${PREFIX}restored"]`)).toBeVisible();

        await uploads.first().locator('[data-testid="backup-restore"]').click();
        await id(page, 'restore-mode-existing').click();
        await pick(page, 'restore-existing', `${PREFIX}restored`);
        await expect(id(page, 'restore-run')).toBeDisabled();
        await id(page, 'tool-confirmation').fill(`${PREFIX}restored`);
        await id(page, 'restore-run').click();
        await finished(page);
        await id(page, 'task-back').click();
        await uploads.first().locator('[data-testid="backup-delete"]').click();
        await page.getByRole('button', { name: 'Delete', exact: true }).click();
        await expect(uploads).toHaveCount(before);
    });

    test('clones a database and runs SQL on both', async ({ page }) => {
        await open(page, '/tools/clone');
        await pick(page, 'clone-source-database', SHOP);
        await id(page, 'clone-name').fill(COPY);
        await id(page, 'clone-run').click();
        await finished(page);

        await open(page, '/tools/run-sql');
        await choose(page, SHOP, COPY);
        await id(page, 'script-sql').fill("UPDATE customer SET name = 'changed'; SELECT count(*) AS changed FROM customer WHERE name = 'changed'");
        await id(page, 'script-run').click();
        await finished(page);
        await expect(id(page, 'task-step').first()).toContainText('UPDATE 20');
        await id(page, 'task-back').click();
        await id(page, 'script-mode-TRANSACTION').click();
        await expect(id(page, 'script-run')).toBeDisabled();
        await id(page, 'script-sql').fill("INSERT INTO customer SELECT 100, count(*)::text FROM customer WHERE name = 'changed'");
        await id(page, 'tool-confirmation').fill('2');
        await id(page, 'script-run').click();
        await finished(page);

        await open(page, '/tools/search');
        await choose(page, SHOP, COPY);
        await id(page, 'search-term').fill('customer_id');
        await id(page, 'search-run').click();
        await expect(id(page, 'search-names').locator('tbody tr')).toHaveCount(2);
        await id(page, 'search-mode-values').click();
        await id(page, 'search-term').fill('name 7');
        await id(page, 'search-run').click();
        await finished(page);
        // The test run changed nothing, so the original names are still there.
        await expect(id(page, 'search-match')).toHaveCount(2);
    });

    test('syncs several databases to another server', async ({ page }) => {
        await addSecondServer(page);
        await runSql(page, database, dropAll([SHOP]));
        await open(page, '/sync');
        await pick(page, 'sync-source-connection', FIRST_PORT);
        await pick(page, 'sync-target-connection', SECOND_PORT);
        await id(page, 'sync-scope-all').click();
        const pair = page.locator(`[data-testid="sync-all-pair"][data-database="${SHOP}"]`);
        await expect(pair).toContainText('Will be created');
        await id(page, 'sync-all-select').click();
        await expect(id(page, 'sync-all-count')).toContainText('0 selected');
        await pair.getByRole('checkbox').click();
        await id(page, 'sync-all-write').click();
        await finished(page);
        await expect(id(page, 'task-step')).toContainText('The database was created.');

        await id(page, 'task-back').click();
        await expect(pair).toContainText('Exists');
        await id(page, 'sync-all-compare').click();
        await finished(page);
        await expect(id(page, 'task-step')).toContainText('No differences.');

        await runSql(page, SHOP, "UPDATE customer SET name = 'other' WHERE id = 1; INSERT INTO customer VALUES (500, 'extra')");
        await open(page, '/sync');
        await pick(page, 'sync-source-connection', FIRST_PORT);
        await pick(page, 'sync-target-connection', SECOND_PORT);
        await id(page, 'sync-scope-all').click();
        await id(page, 'sync-all-select').click();
        await pair.getByRole('checkbox').click();
        await id(page, 'sync-all-update').click();
        await id(page, 'sync-all-delete').click();
        await expect(id(page, 'sync-all-write')).toBeDisabled();
        await id(page, 'tool-confirmation').fill(SHOP);
        await id(page, 'sync-all-write').click();
        await finished(page);
        await expect(id(page, 'task-counts')).toContainText('1 updated, 1 deleted');
        await id(page, 'task-sync-details').click();
        await expect(id(page, 'sync-job-table').first()).toBeVisible();
        await id(page, 'sync-back').click();
        await expect(id(page, 'task')).toBeVisible();
    });

    test('follows a sync while it runs', async ({ page }) => {
        const big = 'CREATE TABLE big (id int PRIMARY KEY, v text)';
        await runSql(page, SHOP, `${big}; INSERT INTO big SELECT i, repeat(md5(i::text), 4) FROM generate_series(1, 600000) i; ANALYZE big`);
        await addSecondServer(page);
        await runSql(page, database, `${dropAll([SHOP])}; CREATE DATABASE ${SHOP}`);
        await runSql(page, SHOP, big);
        await open(page, '/sync');
        await pick(page, 'sync-source-connection', FIRST_PORT);
        await pick(page, 'sync-target-connection', SECOND_PORT);
        await id(page, 'sync-scope-all').click();
        await id(page, 'sync-all-select').click();
        await page.locator(`[data-testid="sync-all-pair"][data-database="${SHOP}"]`).getByRole('checkbox').click();
        await id(page, 'sync-all-write').click();

        const progress = id(page, 'task-progress');
        await expect(progress).toContainText(SHOP);
        await expect(progress).toContainText(/Writing to public\.big.*[\d,]+ of 600,000 rows/);
        await id(page, 'task-sync-details').click();
        await expect(id(page, 'sync-job').locator('[data-testid="work-progress"]')).toContainText(/public\.big.*[\d,]+ rows/);
        await expect(page.locator('[data-testid="sync-job-table"][data-table="public.big"]')).toHaveAttribute('aria-current', 'true');
        await id(page, 'sync-back').click();

        await expect(progress).toContainText(SHOP);
        await page.route('**/api/query', route => route.abort());
        await expect(id(page, 'work-reconnecting')).toBeVisible();
        await expect(progress).toContainText(SHOP);
        await page.unroute('**/api/query');
        await expect(id(page, 'work-reconnecting')).toHaveCount(0);
        await finished(page);
        await expect(progress).toHaveCount(0);
        await expect(id(page, 'task-counts')).toContainText('602020 added');
    });

    test('shows activity and health, and explains a query', async ({ page }) => {
        await open(page, '/tools/activity');
        await expect(id(page, 'activity-figures')).toContainText('Connections');
        await id(page, 'activity-idle').click();
        await expect(id(page, 'activity-session').first()).toBeVisible();

        await open(page, '/tools/health');
        await pick(page, 'tool-database', SHOP);
        await expect(id(page, 'health-table')).toHaveCount(2);
        await id(page, 'health-vacuum-all').click();
        await finished(page);
        await id(page, 'task-back').click();
        await id(page, 'health-reindex').first().click();
        await finished(page);
        await id(page, 'task-back').click();
        await page.getByRole('tab', { name: 'Foreign keys without index (1)' }).click();
        await id(page, 'health-open-fix').click();
        await expect(id(page, 'script-sql')).toHaveValue(/CREATE INDEX CONCURRENTLY/);
        await id(page, 'script-run').click();
        await finished(page);

        await open(page, '/tools/slow-queries');
        await expect(page.locator('[data-testid="queries-list"], [data-testid="queries-disabled"]')).toBeVisible();
        if (await id(page, 'queries-enable').isVisible()) await id(page, 'queries-enable').click();
        await expect(id(page, 'queries-list')).toBeVisible();
        await id(page, 'queries-explain-own').click();
        await id(page, 'plan-query').fill('SELECT count(*) FROM pg_class');
        await id(page, 'plan-analyze').click();
        await expect(id(page, 'plan-text')).toContainText('actual time');
    });

    test('creates a user with read access and deletes it', async ({ page }) => {
        await open(page, '/tools/users');
        await expect(id(page, 'roles')).toBeVisible();
        await id(page, 'role-create').click();
        await id(page, 'role-name').fill(ROLE);
        await id(page, 'role-generate').click();
        const secret = await id(page, 'role-password').inputValue();
        expect(secret).toMatch(/^[\w-]{24}$/);
        await choose(page, SHOP);
        await id(page, 'role-preview').click();
        await expect(id(page, 'role-plan')).toContainText(`CREATE ROLE`);
        await expect(id(page, 'role-plan')).not.toContainText(secret);
        await id(page, 'role-apply').click();
        const role = page.locator(`[data-testid="role"][data-role="${ROLE}"]`);
        await expect(role).toBeVisible();
        await role.locator('[data-testid="role-DROP"]').click();
        await id(page, 'role-preview').click();
        await expect(id(page, 'role-apply')).toBeDisabled();
        await id(page, 'tool-confirmation').fill(ROLE);
        await id(page, 'role-apply').click();
        await expect(role).toHaveCount(0);
    });

    test('schedules a backup and respects the read-only lock', async ({ page }) => {
        const name = `${PREFIX}nightly`;
        await open(page, '/tools/schedules');
        const schedule = page.locator(`[data-testid="schedule"][data-name="${name}"]`);
        await id(page, 'schedule-new').click();
        await id(page, 'schedule-name').fill(name);
        await id(page, 'schedule-scope-some').click();
        await choose(page, SHOP);
        await id(page, 'schedule-clock').fill('03:15');
        await id(page, 'schedule-save').click();
        await expect(schedule).toContainText('Every day at 03:15');
        await schedule.locator('[data-testid="schedule-run"]').click();
        await finished(page);
        await id(page, 'task-back').click();
        await expect(id(page, 'tool-recent-databases').first()).toHaveText(SHOP);
        await expect(schedule.locator('[data-testid="task-status"]')).toHaveCount(0);

        await schedule.locator('[data-testid="schedule-enabled"]').click();
        await expect(schedule.locator('[data-testid="schedule-enabled"]')).not.toBeChecked();
        await schedule.locator('[data-testid="schedule-edit"]').click();
        await expect(id(page, 'schedule-name')).toHaveValue(name);
        await expect(id(page, 'schedule-keep')).toHaveValue('7');
        await expect(page.getByRole('dialog').locator(`[data-database="${SHOP}"]`).getByRole('checkbox')).toBeChecked();
        await id(page, 'schedule-clock').fill('04:45');
        await id(page, 'schedule-save').click();
        await expect(schedule).toContainText('Every day at 04:45');
        await expect(schedule.locator('[data-testid="schedule-enabled"]')).not.toBeChecked();
        await schedule.locator('[data-testid="schedule-enabled"]').click();

        await runSql(page, database, dropAll([SHOP]));
        await open(page, '/tools/schedules');
        await schedule.locator('[data-testid="schedule-run"]').click();
        await finished(page, 'FAILED');
        await id(page, 'task-back').click();
        await expect(schedule.locator('[data-testid="task-status"]')).toHaveAttribute('data-status', 'FAILED');
        await runSql(page, database, `CREATE DATABASE ${SHOP}`);
        await runSql(page, SHOP, shop);

        await profileButton(page).click();
        await id(page, 'toggle-read-only').click();
        await open(page, '/tools/clone');
        await expect(id(page, 'tool-locked')).toBeVisible();
        await open(page, '/tools/run-sql');
        await choose(page, SHOP);
        await id(page, 'script-sql').fill('DELETE FROM invoice');
        await id(page, 'script-run').click();
        await finished(page, 'FAILED');
        await profileButton(page).click();
        await id(page, 'toggle-read-only').click();

        await open(page, '/tools/schedules');
        await expect(schedule.locator('[data-testid="schedule-enabled"]')).toBeChecked();
        await schedule.locator('[data-testid="schedule-delete"]').click();
        await page.getByRole('alertdialog').or(page.getByRole('dialog')).getByRole('button', { name: 'Delete', exact: true }).click();
        await expect(schedule).toHaveCount(0);
    });
});
