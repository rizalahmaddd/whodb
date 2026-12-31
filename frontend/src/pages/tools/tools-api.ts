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
import type { SourceDatabasesQuery, SourceTaskFieldsFragment, SourceTaskInput } from '@graphql';
import { SourceDatabasesDocument, SourceTaskDocument, SourceTaskStatus, StartSourceTaskDocument } from '@graphql';
import { useCallback, useEffect, useMemo, useRef } from 'react';
import { useNavigate, useSearchParams } from 'react-router-dom';
import { findSourceTypeItem } from '@/config/source-types';
import { graphqlClient } from '@/config/graphql-client';
import { useSourceTypeItems } from '@/hooks/useSourceCatalog';
import type { LocalLoginProfile } from '@/store/auth';
import { useAppSelector } from '@/store/hooks';
import { withBasePath } from '@/utils/base-path';
import { getProfileLabels } from '@/utils/profile-labels';

/** A database of a server. */
export type ServerDatabase = SourceDatabasesQuery['SourceDatabases'][number];

/** A task with its steps. */
export type ToolTask = SourceTaskFieldsFragment;

/** The query parameter that opens a task on the page of its tool. */
export const taskParam = 'task';

/** Marks that a sync job was opened from a task, where its back button returns to. */
export const fromTask = 'task';

/** The connections of this session that the tools can work with. */
export type ToolConnections = {
    profiles: LocalLoginProfile[];
    labels: Map<string, string>;
    current: LocalLoginProfile | undefined;
    isLocked: (id: string) => boolean;
};

/** Lists the connections of this session that support the tools. */
export function useToolConnections(): ToolConnections {
    const allProfiles = useAppSelector(state => state.auth.profiles);
    const current = useAppSelector(state => state.auth.current);
    const { items, loading } = useSourceTypeItems();
    return useMemo(() => {
        const profiles = allProfiles.filter(profile => profile.Connected && findSourceTypeItem(items, profile.Type)?.traits?.query.supportsTools);
        return {
            profiles,
            labels: getProfileLabels(profiles, items),
            // Forms read this once, so it cannot wait for the catalog that tells what is supported.
            current: loading ? current : profiles.find(profile => profile.Id === current?.Id),
            isLocked: id => profiles.some(profile => profile.Id === id && profile.ReadOnly),
        };
    }, [allProfiles, current, items, loading]);
}

/** Runs a callback each time an open task is closed, because it may have changed what a page shows. */
export function useAfterTask(callback: () => void): void {
    const open = useSearchParams()[0].has(taskParam);
    const wasOpen = useRef(open);
    useEffect(() => {
        if (wasOpen.current && !open) callback();
        wasOpen.current = open;
    }, [callback, open]);
}

/** Lists the databases of a connection, except the templates of the system. */
export function useDatabases(connectionId: string): { databases: ServerDatabase[]; loading: boolean; error: string } {
    const { data, loading, error, refetch } = useQuery(SourceDatabasesDocument, { variables: { connectionId }, skip: !connectionId, fetchPolicy: 'network-only' });
    useAfterTask(useCallback(() => { if (connectionId) void refetch(); }, [connectionId, refetch]));
    return { databases: useMemo(() => data?.SourceDatabases ?? [], [data]), loading, error: error?.message ?? '' };
}

const pollInterval = 1000;

/** Loads a task and follows it while it runs. */
export function useToolTask(id: string): { task: ToolTask | undefined; error: string; offline: boolean; refetch: () => void } {
    const { data: latest, previousData, error, refetch, startPolling, stopPolling } = useQuery(SourceTaskDocument, { variables: { id }, fetchPolicy: 'network-only' });
    const data = latest ?? previousData;
    const task = data?.SourceTask;
    const running = task?.Status === SourceTaskStatus.Running;
    useEffect(() => {
        if (!running) return;
        startPolling(pollInterval);
        return stopPolling;
    }, [running, startPolling, stopPolling]);
    return { task, error: task ? '' : (error?.message ?? ''), offline: running && error !== undefined, refetch: () => { void refetch(); } };
}

/** Starts a task and returns its ID. */
export async function startTask(task: SourceTaskInput): Promise<string> {
    const { data } = await graphqlClient.mutate({ mutation: StartSourceTaskDocument, variables: { task } });
    if (!data) throw new Error('The server returned no task');
    return data.StartSourceTask.Id;
}

/** Returns a function that opens a task on the current page or on another one. */
export function useOpenTask(): (id: string, path?: string) => void {
    const navigate = useNavigate();
    return useCallback((id, path) => { void navigate({ pathname: path, search: `?${taskParam}=${encodeURIComponent(id)}` }); }, [navigate]);
}

/** Address a backup is downloaded from. */
export function backupUrl(id: string): string {
    return withBasePath(`/api/source-backups/${encodeURIComponent(id)}`);
}

/** Formats a duration for people. */
export function formatDuration(seconds: number): string {
    if (seconds < 1) return `${Math.round(seconds * 1000).toLocaleString()} ms`;
    if (seconds < 60) return `${seconds.toLocaleString(undefined, { maximumFractionDigits: 1 })} s`;
    const units: [string, number][] = [['d', 86400], ['h', 3600], ['m', 60], ['s', 1]];
    const first = units.findIndex(([, size]) => seconds >= size);
    let rest = Math.floor(seconds);
    return units.slice(first, first + 2).map(([unit, size]) => {
        const count = Math.floor(rest / size);
        rest -= count * size;
        return `${count} ${unit}`;
    }).join(' ');
}

/** Formats a share between 0 and 1. */
export function formatRatio(ratio: number): string {
    return ratio.toLocaleString(undefined, { style: 'percent', maximumFractionDigits: 1 });
}
