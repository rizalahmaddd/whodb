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
import { WhoDB } from '../../support/whodb.mjs';

const postgres = getDatabaseConfig('postgres');
const FIRST_PORT = String(postgres.connection.port);
// The SSL variant is the second Postgres server of the E2E stack.
const SECOND_PORT = process.env.E2E_SECOND_POSTGRES_PORT || '5433';
const { host, user, password, database } = postgres.connection;

const profileButton = (page) => page.locator('[data-testid="sidebar-profile"]');
const profileOption = (page, name) => page.locator('[role="option"]').filter({ hasText: name });

/** Reads the unique id of the server that answers this tab's queries. */
async function serverId(page) {
    const whodb = new WhoDB(page);
    await page.locator('[href="/scratchpad"]').click();
    await whodb.writeCode(0, 'SELECT system_identifier::text FROM pg_control_system()');
    await whodb.runCode(0);
    const { rows } = await whodb.getCellQueryOutput(0);
    return rows[0].find(cell => /^\d{10,}$/.test(cell));
}

async function addSecondServer(page) {
    await profileButton(page).click();
    await page.getByText('Add Another Profile').click();
    const form = page.getByRole('dialog');
    await form.locator('[data-testid="database-type-select"]').click();
    await page.locator('[data-value="Postgres"]').click();
    await form.locator('[data-testid="hostname"]').fill(host);
    await form.locator('[data-testid="port"]').fill(SECOND_PORT);
    await form.locator('[data-testid="username"]').fill(user);
    await form.locator('[data-testid="password"]').fill(password);
    await form.locator('[data-testid="database"]').fill(database);
    await form.locator('[data-testid="login-button"]').click();
    await expect(form).toBeHidden();
    await expect(profileButton(page)).toContainText(SECOND_PORT);
}

async function switchTo(page, name) {
    await profileButton(page).click();
    await profileOption(page, name).click();
    await expect(profileButton(page)).toContainText(name);
}

async function rename(page, name) {
    await profileButton(page).click();
    await page.getByText('Rename Profile').click();
    await page.locator('[data-testid="rename-profile-input"]').fill(name);
    await page.locator('[data-testid="rename-profile-save"]').click();
    await expect(profileButton(page)).toContainText(name);
}

test.describe('Several Postgres servers in one session', () => {
    const targetDB = process.env.DATABASE;
    test.skip(() => targetDB && targetDB !== 'default' && targetDB !== 'postgres', 'Requires the Postgres servers');

    test.beforeEach(async ({ whodb, page }) => {
        await whodb.login('Postgres', host, user, password, database, { Port: FIRST_PORT });
        await expect(profileButton(page)).toBeVisible();
    });

    test('switches servers without logging in again, also after a reload', async ({ page }) => {
        const first = await serverId(page);
        await addSecondServer(page);
        const second = await serverId(page);
        expect(second).not.toEqual(first);

        const operations = [];
        page.on('request', request => {
            if (request.url().includes('/api/query')) operations.push(request.postDataJSON()?.operationName);
        });
        await switchTo(page, FIRST_PORT);
        expect(await serverId(page)).toEqual(first);

        await page.reload();
        await expect(profileButton(page)).toContainText(FIRST_PORT);
        expect(await serverId(page)).toEqual(first);
        await switchTo(page, SECOND_PORT);
        expect(await serverId(page)).toEqual(second);
        expect(operations).not.toContain('LoginSource');
    });

    test('keeps each tab on its own server and database', async ({ page, context }) => {
        const first = await serverId(page);
        await addSecondServer(page);
        const second = await serverId(page);

        const otherTab = await context.newPage();
        await otherTab.goto(page.url());
        await switchTo(otherTab, FIRST_PORT);
        expect(await serverId(otherTab)).toEqual(first);
        expect(await serverId(page)).toEqual(second);

        await switchTo(otherTab, SECOND_PORT);
        await otherTab.locator('[data-testid="sidebar-database"]').click();
        await otherTab.locator('[role="option"]').filter({ hasText: /^postgres$/ }).click();
        await expect(otherTab.locator('[data-testid="sidebar-database"]')).toContainText('postgres');
        await otherTab.reload();
        await expect(otherTab.locator('[data-testid="sidebar-database"]')).toContainText('postgres');
        await page.reload();
        await expect(page.locator('[data-testid="sidebar-database"]')).toContainText(database);
        expect(await serverId(page)).toEqual(second);
    });

    test('keeps connection names after a reload', async ({ page }) => {
        await addSecondServer(page);
        await rename(page, 'Staging');
        await page.reload();
        await expect(profileButton(page)).toContainText('Staging');
    });

    test('reuses the connection when logging in to it again', async ({ page }) => {
        await rename(page, 'Prod');
        await page.goto('/login');
        await page.locator('[data-testid="database-type-select"]').click();
        await page.locator('[data-value="Postgres"]').click();
        for (const [field, value] of Object.entries({ hostname: host, port: FIRST_PORT, username: user, password, database })) {
            await page.locator(`[data-testid="${field}"]`).fill(value);
        }
        await page.locator('[data-testid="login-button"]').click();
        await expect(profileButton(page)).toContainText('Prod');
        await profileButton(page).click();
        await expect(profileOption(page, `${host} [${user}]`)).toHaveCount(0);
        await expect(profileOption(page, 'Prod')).toHaveCount(1);
    });

    test('logs in without a database name and picks one afterwards', async ({ page, context }) => {
        await page.goto('/login');
        await page.locator('[data-testid="database-type-select"]').click();
        await page.locator('[data-value="Postgres"]').click();
        for (const [field, value] of Object.entries({ hostname: host, port: FIRST_PORT, username: user, password })) {
            await page.locator(`[data-testid="${field}"]`).fill(value);
        }
        await page.locator('[data-testid="login-button"]').click();
        const databaseSelect = page.locator('[data-testid="sidebar-database"]');
        await expect(databaseSelect).toContainText('postgres');
        await databaseSelect.click();
        await page.locator(`[data-value="${database}"]`).click();
        await expect(databaseSelect).toContainText(database);

        const newTab = await context.newPage();
        await newTab.goto('/storage-unit');
        await expect(newTab.locator('[data-testid="sidebar-database"]')).toContainText(database);
        await newTab.locator('[data-testid="sidebar-schema"]').click();
        await newTab.locator(`[data-value="${postgres.schema}"]`).click();
        await expect(newTab.locator('[data-testid="storage-unit-name"]').filter({ hasText: /^users$/ })).toBeVisible();
    });

    test('disconnects one server and keeps the other', async ({ page, context }) => {
        const first = await serverId(page);
        await addSecondServer(page);
        await rename(page, 'Staging');
        await switchTo(page, `${host} [${user}]`);
        await rename(page, 'Prod');
        await switchTo(page, 'Staging');

        const otherTab = await context.newPage();
        await otherTab.goto(page.url());
        await expect(profileButton(otherTab)).toContainText('Staging');

        const removed = page.waitForResponse(response =>
            response.request().postDataJSON?.()?.operationName === 'RemoveSourceConnection');
        await page.getByRole('button', { name: 'Disconnect' }).click();
        await page.getByRole('dialog').getByText('Prod').click();
        expect((await (await removed).json()).errors).toBeUndefined();
        expect(await serverId(page)).toEqual(first);

        await page.reload();
        await expect(profileButton(page)).toContainText('Prod');
        await profileButton(page).click();
        await expect(profileOption(page, 'Staging')).toHaveCount(0);

        // The other tab must stop, not continue on a server it did not select.
        await otherTab.locator('[href="/graph"]').click();
        await expect(otherTab).toHaveURL(/\/login/);
    });
});
