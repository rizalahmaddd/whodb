/**
 * Copyright 2025 Clidey, Inc.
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

const storageKey = 'whodb.tab-connection';
const lastUsedKey = 'whodb.last-used-connection';

/** The connection and database a browser tab is working on. */
export interface TabConnection {
    id: string;
    database: string;
}

/** What a newly opened tab starts from, shared by all tabs. */
export interface LastUsedConnection {
    id: string;
    /** Last selected database of each connection, by connection id. */
    databases: Record<string, string>;
}

/** Reads the connection and databases used most recently in any tab. */
export function readLastUsedConnection(): LastUsedConnection {
    const stored = localStorage.getItem(lastUsedKey);
    return stored ? JSON.parse(stored) as LastUsedConnection : { id: '', databases: {} };
}

/** Forgets the databases of connections the session no longer holds. */
export function pruneLastUsedConnection(heldIds: readonly string[]): void {
    const { id, databases } = readLastUsedConnection();
    const held = Object.entries(databases).filter(([connectionId]) => heldIds.includes(connectionId));
    localStorage.setItem(lastUsedKey, JSON.stringify({ id, databases: Object.fromEntries(held) }));
}

/** Reads the connection this tab used before a page reload. */
export function readTabConnection(): TabConnection | null {
    const stored = sessionStorage.getItem(storageKey);
    return stored ? JSON.parse(stored) as TabConnection : null;
}

/**
 * Remembers the tab's connection across page reloads. sessionStorage is per tab,
 * so each tab can stay on a different connection. New tabs start from the last one used.
 */
export function writeTabConnection(connection: TabConnection | null): void {
    if (connection) {
        sessionStorage.setItem(storageKey, JSON.stringify(connection));
        const { databases } = readLastUsedConnection();
        localStorage.setItem(lastUsedKey, JSON.stringify({
            id: connection.id,
            databases: { ...databases, [connection.id]: connection.database },
        }));
    } else {
        sessionStorage.removeItem(storageKey);
    }
}
