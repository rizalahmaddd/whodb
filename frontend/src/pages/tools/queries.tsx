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

import { useLazyQuery, useMutation, useQuery } from '@apollo/client/react';
import { Alert, AlertDescription, Button, ConfirmDialog, CopyButton, Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, TextArea, toast } from '@clidey/ux';
import type { SourceSyncSideInput } from '@graphql';
import { EnableSourceStatementStatsDocument, ResetSourceStatementStatsDocument, SourceQueryPlanDocument, SourceStatementOrder, SourceStatementStatsDocument } from '@graphql';
import type { FC } from 'react';
import { useState } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import { ConnectionPicker, DatabasePicker, ErrorNote, LockedNote, PlainTable } from './parts';
import { ToolPage } from './tool-page';
import { formatDuration, formatRatio, useDatabases, useToolConnections } from './tools-api';

const PlanDialog: FC<{ side: SourceSyncSideInput; query: string; onClose: () => void }> = ({ side, query: initial, onClose }) => {
    const { t } = useTranslation('pages/tools');
    const [query, setQuery] = useState(initial);
    const [explain, { loading }] = useLazyQuery(SourceQueryPlanDocument, { fetchPolicy: 'network-only' });
    const [plan, setPlan] = useState('');
    const [error, setError] = useState('');
    const run = async (analyze: boolean) => {
        setError('');
        setPlan('');
        try {
            const { data, error: failure } = await explain({ variables: { side, query, analyze } });
            if (failure) throw failure;
            setPlan(data?.SourceQueryPlan ?? '');
        } catch (failure) {
            setError(errorMessage(failure));
        }
    };
    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-4xl" data-testid="plan-dialog">
                <DialogHeader><DialogTitle>{t('planTitle')}</DialogTitle><DialogDescription>{t('planDescription')}</DialogDescription></DialogHeader>
                <div className="flex min-w-0 flex-col gap-3">
                    <Label htmlFor="plan-query">{t('query')}</Label>
                    <TextArea id="plan-query" className="min-h-28 font-mono text-sm" value={query} onChange={(event) => { setQuery(event.target.value); }} spellCheck={false} data-testid="plan-query" />
                    <div className="flex flex-wrap gap-2">
                        <Button disabled={loading || !query.trim()} onClick={() => { void run(false); }} data-testid="plan-run">{t('showPlan')}</Button>
                        <Button variant="outline" disabled={loading || !query.trim()} onClick={() => { void run(true); }} data-testid="plan-analyze">{t('runAndMeasure')}</Button>
                    </div>
                    <p className="text-xs text-muted-foreground">{t('measureHint')}</p>
                    <ErrorNote message={error} />
                    {plan && <div className="relative"><pre className="max-h-96 overflow-auto rounded-md border border-border p-3 font-mono text-xs" data-testid="plan-text">{plan}</pre><CopyButton className="absolute right-2 top-2" text={plan} size="sm" variant="outline" aria-label={t('copyPlan')} /></div>}
                </div>
            </DialogContent>
        </Dialog>
    );
};

/** Lists the queries that cost the most time and explains them. */
export const QueriesPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const [side, setSide] = useState({ ConnectionId: connections.current?.Id ?? '', Database: connections.current?.Database ?? '' });
    const [order, setOrder] = useState(SourceStatementOrder.TotalTime);
    const [planned, setPlanned] = useState<string>();
    const [resetting, setResetting] = useState(false);
    const { databases, loading: listing, error: listError } = useDatabases(side.ConnectionId);
    const { data, loading, error, refetch } = useQuery(SourceStatementStatsDocument, { variables: { side, order }, skip: !side.ConnectionId || !side.Database, fetchPolicy: 'network-only' });
    const [enable, enabling] = useMutation(EnableSourceStatementStatsDocument, { variables: { side } });
    const [reset] = useMutation(ResetSourceStatementStatsDocument, { variables: { side } });
    const stats = data?.SourceStatementStats;
    const locked = connections.isLocked(side.ConnectionId);

    const change = async (action: () => Promise<unknown>) => {
        try {
            await action();
            await refetch();
        } catch (failure) {
            toast.error(errorMessage(failure));
        }
    };

    return (
        <ToolPage tool="queries" actions={<Button variant="outline" size="sm" disabled={!side.Database} onClick={() => { setPlanned(''); }} data-testid="queries-explain-own">{t('explainOwn')}</Button>}>
            <div className="flex flex-wrap items-end gap-4">
                <ConnectionPicker connections={connections} value={side.ConnectionId} onChange={(id) => { setSide({ ConnectionId: id, Database: connections.profiles.find(profile => profile.Id === id)?.Database ?? '' }); }} label={t('connection')} />
                <DatabasePicker databases={databases} loading={listing} value={side.Database} onChange={(database) => { setSide({ ...side, Database: database }); }} label={t('database')} />
            </div>
            <LockedNote locked={locked} />
            <ErrorNote message={error?.message ?? listError} />
            {loading && !stats && <Loading />}
            {stats && !stats.Installed && (
                <Alert variant="info" data-testid="queries-disabled">
                    <AlertDescription className="flex flex-col items-start gap-3">
                        <span>{stats.Loaded ? t('statsNotEnabled') : t('statsNotLoaded')}</span>
                        {stats.Loaded && <Button size="sm" disabled={locked || enabling.loading} onClick={() => { void change(enable); }} data-testid="queries-enable">{t('enableStats')}</Button>}
                    </AlertDescription>
                </Alert>
            )}
            {stats?.Installed && !stats.Loaded && <Alert variant="info"><AlertDescription>{t('statsNotLoaded')}</AlertDescription></Alert>}
            {stats?.Installed && stats.Loaded && (
                <>
                    <div className="flex flex-wrap items-center gap-3">
                        <Select value={order} onValueChange={(value) => { setOrder(value as SourceStatementOrder); }}>
                            <SelectTrigger className="w-56" aria-label={t('orderBy')}><SelectValue /></SelectTrigger>
                            <SelectContent>{Object.values(SourceStatementOrder).map(value => <SelectItem key={value} value={value}>{t(`order.${value}`)}</SelectItem>)}</SelectContent>
                        </Select>
                        <Button size="sm" variant="outline" onClick={() => { void refetch(); }}>{t('refresh')}</Button>
                        <Button size="sm" variant="outline" disabled={locked} onClick={() => { setResetting(true); }}>{t('resetStats')}</Button>
                    </div>
                    <PlainTable testId="queries-list" minWidth="min-w-[56rem]" headings={[{ key: 'query', label: t('query') }, { key: 'share', label: t('shareOfTime'), right: true }, { key: 'total', label: t('totalTime'), right: true }, { key: 'mean', label: t('meanTime'), right: true }, { key: 'max', label: t('maxTime'), right: true }, { key: 'calls', label: t('calls'), right: true }, { key: 'rows', label: t('rows'), right: true }, { key: 'cache', label: t('cacheHits'), right: true }, { key: 'actions', label: <span className="sr-only">{t('actions')}</span> }]}>
                        {stats.Statements.map(statement => (
                            <tr key={`${statement.User}.${statement.Query}.${statement.Calls}`} data-testid="queries-row">
                                <td className="max-w-md"><p className={`line-clamp-4 break-words font-mono text-xs ${ph.mask}`} title={statement.Query}>{statement.Query}</p><p className="text-xs text-muted-foreground">{statement.User}</p></td>
                                <td className="text-right tabular-nums">{formatRatio(statement.Share)}</td>
                                <td className="whitespace-nowrap text-right tabular-nums">{formatDuration(statement.TotalMillis / 1000)}</td>
                                <td className="whitespace-nowrap text-right tabular-nums">{formatDuration(statement.MeanMillis / 1000)}</td>
                                <td className="whitespace-nowrap text-right tabular-nums">{formatDuration(statement.MaxMillis / 1000)}</td>
                                <td className="text-right tabular-nums">{statement.Calls.toLocaleString()}</td>
                                <td className="text-right tabular-nums">{statement.Rows.toLocaleString()}</td>
                                <td className="text-right tabular-nums">{formatRatio(statement.CacheHitRatio)}</td>
                                <td><Button size="sm" variant="outline" onClick={() => { setPlanned(statement.Query); }}>{t('explain')}</Button></td>
                            </tr>
                        ))}
                        {stats.Statements.length === 0 && <tr><td colSpan={9} className="text-muted-foreground">{t('noStatements')}</td></tr>}
                    </PlainTable>
                </>
            )}
            {planned != null && <PlanDialog side={side} query={planned} onClose={() => { setPlanned(undefined); }} />}
            <ConfirmDialog open={resetting} onOpenChange={setResetting} title={t('resetStatsTitle')} description={t('resetStatsDescription')} confirmLabel={t('resetStats')} cancelLabel={t('cancel')} confirmVariant="destructive" onConfirm={() => { setResetting(false); void change(reset); }} />
        </ToolPage>
    );
};
