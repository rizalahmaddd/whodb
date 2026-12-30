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

import { expect } from '@playwright/test';
import { getDatabaseConfig } from '../database-config.mjs';

const postgres = getDatabaseConfig('postgres');
/** Port of the first Postgres server. */
export const FIRST_PORT = String(postgres.connection.port);
/** Port of the second server, the SSL variant of the E2E stack. */
export const SECOND_PORT = process.env.E2E_SECOND_POSTGRES_PORT || '5433';

/** The profile menu in the sidebar. */
export const profileButton = (page) => page.locator('[data-testid="sidebar-profile"]');
/** One connection in the open profile menu. */
export const profileOption = (page, name) => page.locator('[role="option"]').filter({ hasText: name });

/** Logs in to the second server next to the first. */
export async function addSecondServer(page) {
    const { host, user, password, database } = postgres.connection;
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

/** Moves the tab to another connection. */
export async function switchTo(page, name) {
    await profileButton(page).click();
    await profileOption(page, name).click();
    await expect(profileButton(page)).toContainText(name);
}
