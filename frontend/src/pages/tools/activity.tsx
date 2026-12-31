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

import { useMutation, useQuery } from '@apollo/client/react';
import { Alert, AlertDescription, Badge, Button, cn, ConfirmDialog, IconRefresh, Input, toast } from '@clidey/ux';
import type { SourceServerActivityQuery } from '@graphql';
import { EndSourceServerSessionDocument, SourceServerActivityDocument } from '@graphql';
import type { FC } from 'react';
import { useMemo, useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import { ConnectionPicker, ErrorNote, Figure, LockedNote, OptionRow, PlainTable } from './parts';
import { ToolPage } from './tool-page';
import { formatDuration, formatRatio, useToolConnections } from './tools-api';

type Session = SourceServerActivityQuery['SourceServerActivity']['Sessions'][number];

const refreshInterval = 5000;
const slowSeconds = 60;

/** Shows who is connected, what runs, and what blocks what. */
export const ActivityPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const [chosen, setChosen] = useState('');
    const connectionId = chosen || (connections.current?.Id ?? '');
    const [live, setLive] = useState(true);
    const [idle, setIdle] = useState(false);
    const [search, setSearch] = useState('');
    const [ending, setEnding] = useState<{ session: Session; terminate: boolean }>();
    const { data, error, refetch } = useQuery(SourceServerActivityDocument, {
        variables: { connectionId }, skip: !connectionId, fetchPolicy: 'network-only', pollInterval: live && !ending ? refreshInterval : 0, skipPollAttempt: () => document.hidden,
    });
    const [endSession] = useMutation(EndSourceServerSessionDocument);
    const activity = data?.SourceServerActivity;
    const locked = connections.isLocked(connectionId);

    const blockers = useMemo(() => new Set(activity?.Sessions.flatMap(session => session.BlockedBy)), [activity]);
    const text = search.trim().toLowerCase();
    const sessions = (activity?.Sessions ?? []).filter(session =>
        (idle || session.State !== 'idle' || blockers.has(session.Pid))
        && (!text || [session.Database, session.User, session.Application, session.Query, String(session.Pid)].some(value => value.toLowerCase().includes(text))));

    const end = async () => {
        if (!ending) return;
        const { session, terminate } = ending;
        setEnding(undefined);
        try {
            const { data: ended } = await endSession({ variables: { connectionId, pid: session.Pid, startedAt: session.StartedAt, terminate } });
            if (ended?.EndSourceServerSession.Status) toast.success(terminate ? t('sessionEnded', { pid: session.Pid }) : t('queryCancelled', { pid: session.Pid }));
            else toast.info(t('sessionGone', { pid: session.Pid }));
            await refetch();
        } catch (failure) {
            toast.error(errorMessage(failure));
        }
    };

    return (
        <ToolPage tool="activity">
            <ConnectionPicker connections={connections} value={connectionId} onChange={setChosen} label={t('connection')} />
            <LockedNote locked={locked} />
            <ErrorNote message={error?.message ?? ''} />
            {activity && (
                <>
                    <div className="flex flex-wrap gap-3" data-testid="activity-figures">
                        <Figure label={t('connections')} value={`${activity.Connections} / ${activity.MaxConnections}`} warn={activity.Connections >= activity.MaxConnections * 0.9} />
                        <Figure label={t('cacheHits')} value={formatRatio(activity.CacheHitRatio)} />
                        <Figure label={t('uptime')} value={formatDuration((Date.now() - new Date(activity.StartedAt).getTime()) / 1000)} />
                        <Figure label={t('version')} value={activity.Version} />
                    </div>
                    {activity.Limited && <Alert variant="info"><AlertDescription>{t('activityLimited')}</AlertDescription></Alert>}
                    <div className="flex flex-wrap items-center gap-4">
                        <Input className="w-full sm:w-72" value={search} onChange={(event) => { setSearch(event.target.value); }} placeholder={t('searchSessions')} aria-label={t('searchSessions')} data-testid="activity-search" />
                        <OptionRow checked={idle} onChange={setIdle} label={t('showIdle')} testId="activity-idle" />
                        <OptionRow checked={live} onChange={setLive} label={t('autoRefresh')} />
                        <Button size="sm" variant="outline" className="ml-auto" onClick={() => { void refetch(); }}><IconRefresh className="size-4" />{t('refresh')}</Button>
                    </div>
                    <PlainTable
                        testId="activity-sessions" minWidth="min-w-[60rem]"
                        headings={[{ key: 'pid', label: 'PID' }, { key: 'who', label: t('user') }, { key: 'state', label: t('stateLabel') }, { key: 'time', label: t('duration'), right: true }, { key: 'query', label: t('query') }, { key: 'actions', label: <span className="sr-only">{t('actions')}</span> }]}
                    >
                        {sessions.map(session => (
                            <tr key={`${session.Pid}-${session.StartedAt}`} data-testid="activity-session" data-pid={session.Pid}>
                                <td className="tabular-nums">{session.Pid}</td>
                                <td><p className={ph.mask}>{[session.User, session.Database].filter(Boolean).join(' / ')}</p><p className="text-xs text-muted-foreground">{[session.Application, session.Client].filter(Boolean).join(' · ')}</p></td>
                                <td>
                                    <Badge variant={session.State === 'active' ? 'default' : 'outline'}>{session.State}</Badge>
                                    {session.BlockedBy.length > 0 && <p className="mt-1 text-xs font-medium text-destructive" data-testid="activity-blocked">{t('blockedBy', { pids: session.BlockedBy.join(', ') })}</p>}
                                    {blockers.has(session.Pid) && <p className="mt-1 text-xs font-medium text-destructive">{t('blocksOthers')}</p>}
                                    {session.Wait && <p className="mt-1 text-xs text-muted-foreground">{t('waitsFor', { wait: session.Wait })}</p>}
                                </td>
                                <td className={cn('whitespace-nowrap text-right tabular-nums', session.State !== 'idle' && session.Seconds >= slowSeconds && 'font-medium text-destructive')}>{formatDuration(session.Seconds)}</td>
                                <td className="max-w-md"><p className={`line-clamp-4 break-words font-mono text-xs ${ph.mask}`} title={session.Query}>{session.Query}</p></td>
                                <td>
                                    {session.Own ? <span className="text-xs text-muted-foreground">{t('ownSession')}</span> : (
                                        <div className="flex justify-end gap-2">
                                            {session.State === 'active' && <Button size="sm" variant="outline" disabled={locked} onClick={() => { setEnding({ session, terminate: false }); }} data-testid="activity-cancel">{t('cancelQuery')}</Button>}
                                            <Button size="sm" variant="outline" disabled={locked} onClick={() => { setEnding({ session, terminate: true }); }} data-testid="activity-end">{t('endSession')}</Button>
                                        </div>
                                    )}
                                </td>
                            </tr>
                        ))}
                        {sessions.length === 0 && <tr><td colSpan={6} className="text-muted-foreground">{t('noSessions')}</td></tr>}
                    </PlainTable>
                </>
            )}
            <ConfirmDialog
                open={ending != null} onOpenChange={(open) => { if (!open) setEnding(undefined); }}
                title={ending?.terminate ? t('endSessionTitle', { pid: ending.session.Pid }) : t('cancelQueryTitle', { pid: ending?.session.Pid ?? 0 })}
                description={ending?.terminate ? t('endSessionDescription') : t('cancelQueryDescription')}
                confirmLabel={ending?.terminate ? t('endSession') : t('cancelQuery')} cancelLabel={t('keep')} confirmVariant="destructive" onConfirm={() => { void end(); }}
            />
        </ToolPage>
    );
};
