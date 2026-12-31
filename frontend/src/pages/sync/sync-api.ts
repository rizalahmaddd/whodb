/**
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

import { useQuery } from '@apollo/client/react';
import type { SourceSyncJobFieldsFragment, SourceSyncOptionsInput, SourceSyncSideInput, SourceSyncSubsetInput, SourceSyncTableInput } from '@graphql';
import { SourceFieldOptionsDocument, SourceSyncJobDocument, SourceSyncStatus } from '@graphql';
import { useEffect, useState } from 'react';
import { graphqlClient } from '@/config/graphql-client';
import type { LocalLoginProfile } from '@/store/auth';
import { connectionHeaders } from '@/utils/auth-headers';

/** A sync job as the API returns it. */
export type SyncJob = SourceSyncJobFieldsFragment;

/** One side of a sync as chosen on the page. */
export type SyncSide = SourceSyncSideInput;

/** Both sides, once a database is chosen on each. */
export type SyncSides = { from: SyncSide; to: SyncSide };

/** What a saved profile restores on the data tab. */
export type DataSetup = {
    mode: 'tables' | 'subset';
    selected: string[];
    options: Record<string, TableOptions>;
    subset: SourceSyncSubsetInput;
};

/** Per-table choices: columns, filter, and masks. */
export type TableOptions = Pick<SourceSyncTableInput, 'Columns' | 'Where' | 'Masks'>;

/** The data tab before anything is chosen. */
export const emptyDataSetup: DataSetup = {
    mode: 'tables',
    selected: [],
    options: {},
    subset: { Schema: '', Table: '', Where: '', ChildDepth: 1, Relations: [] },
};

/** Options of a sync that only adds rows, the safest way to write. */
export const insertOnly: SourceSyncOptionsInput = { Insert: true, Update: false, Delete: false, Backup: false };

/** Returns the message of anything thrown. */
export function errorMessage(error: unknown): string {
    return error instanceof Error ? error.message : String(error);
}

/** Lists the databases of a connection, which need not be the tab's own. */
export function useConnectionDatabases(profile: LocalLoginProfile | undefined): { databases: string[]; loading: boolean; error: string } {
    const [state, setState] = useState({ id: '', databases: [] as string[], error: '' });
    const id = profile?.Id;
    const sourceType = profile?.Type;
    useEffect(() => {
        if (!id || !sourceType) return;
        let stale = false;
        graphqlClient.query({
            query: SourceFieldOptionsDocument,
            variables: { sourceType },
            // Deduplication ignores headers, so both sides would get the same list.
            context: { headers: connectionHeaders(id), queryDeduplication: false },
        }).then(
            ({ data }) => { if (!stale) setState({ id, databases: data?.SourceFieldOptions ?? [], error: '' }); },
            (error: unknown) => { if (!stale) setState({ id, databases: [], error: errorMessage(error) }); },
        );
        return () => { stale = true; };
    }, [id, sourceType]);
    const current = state.id === id;
    return { databases: current ? state.databases : [], loading: Boolean(id) && !current, error: current ? state.error : '' };
}

const pollInterval = 1000;

/** Loads a job and follows it while it runs. */
export function useSyncJob(id: string): { job: SyncJob | undefined; error: string; offline: boolean; refetch: () => void } {
    const { data: latest, previousData, error, refetch, startPolling, stopPolling } = useQuery(SourceSyncJobDocument, { variables: { id }, fetchPolicy: 'network-only' });
    const data = latest ?? previousData;
    const job = data?.SourceSyncJob;
    const running = job?.Status === SourceSyncStatus.Running;
    useEffect(() => {
        if (!running) return;
        startPolling(pollInterval);
        return stopPolling;
    }, [running, startPolling, stopPolling]);
    return { job, error: job ? '' : (error?.message ?? ''), offline: running && error !== undefined, refetch: () => { void refetch(); } };
}

/** Saves text as a file from the browser. */
export function downloadText(name: string, text: string): void {
    const url = URL.createObjectURL(new Blob([text], { type: 'application/sql' }));
    const link = document.createElement('a');
    link.href = url;
    link.download = name;
    link.click();
    URL.revokeObjectURL(url);
}

/** Formats a byte count for people. */
export function formatBytes(bytes: number): string {
    const units = ['B', 'kB', 'MB', 'GB', 'TB'];
    let unit = 0;
    let value = bytes;
    while (value >= 1024 && unit < units.length - 1) {
        value /= 1024;
        unit += 1;
    }
    return `${value.toLocaleString(undefined, { maximumFractionDigits: value < 10 && unit > 0 ? 1 : 0 })} ${units[unit]}`;
}
