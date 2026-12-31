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
import { Alert, AlertDescription, Badge, Button, CopyButton, Tabs, TabsContent, TabsList, TabsTrigger, toast } from '@clidey/ux';
import { SourceDatabaseHealthDocument, SourceIndexIssueKind, SourceMaintenanceAction, SourceTaskKind } from '@graphql';
import type { FC } from 'react';
import { useCallback, useState } from 'react';
import { useNavigate } from 'react-router-dom';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage, formatBytes } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import { ConnectionPicker, DatabasePicker, ErrorNote, Figure, LockedNote, PlainTable } from './parts';
import type { ScriptPreset } from './script';
import { ToolPage } from './tool-page';
import { startTask, useAfterTask, useDatabases, useOpenTask, useToolConnections } from './tools-api';

const FixButtons: FC<{ sql: string; onOpen: (sql: string) => void }> = ({ sql, onOpen }) => {
    const { t } = useTranslation('pages/tools');
    if (!sql) return null;
    return (
        <div className="flex flex-col gap-2">
            <code className="block max-w-md break-words font-mono text-xs">{sql}</code>
            <div className="flex gap-2"><CopyButton text={sql} size="sm" variant="outline" aria-label={t('copySql')} /><Button size="sm" variant="outline" onClick={() => { onOpen(sql); }} data-testid="health-open-fix">{t('openInRunSql')}</Button></div>
        </div>
    );
};

/** Finds what makes a database large or slow and what may break later. */
export const HealthPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const openTask = useOpenTask();
    const navigate = useNavigate();
    const [side, setSide] = useState({ ConnectionId: connections.current?.Id ?? '', Database: connections.current?.Database ?? '' });
    const { databases, loading: listing, error: listError } = useDatabases(side.ConnectionId);
    const { data, loading, error, refetch } = useQuery(SourceDatabaseHealthDocument, { variables: { side }, skip: !side.ConnectionId || !side.Database, fetchPolicy: 'network-only' });
    const chosen = Boolean(side.ConnectionId && side.Database);
    useAfterTask(useCallback(() => { if (chosen) void refetch(); }, [chosen, refetch]));
    const health = data?.SourceDatabaseHealth;
    const locked = connections.isLocked(side.ConnectionId);
    const [busy, setBusy] = useState(false);

    const maintain = async (action: SourceMaintenanceAction, schema = '', table = '') => {
        setBusy(true);
        try {
            openTask(await startTask({ Kind: SourceTaskKind.Maintain, Items: [{ ConnectionId: side.ConnectionId, Database: side.Database }], Action: action, Schema: schema, Table: table }));
        } catch (failure) {
            toast.error(errorMessage(failure));
        } finally {
            setBusy(false);
        }
    };
    const openFix = (sql: string) => {
        const preset: ScriptPreset = { connectionId: side.ConnectionId, database: side.Database, script: sql };
        void navigate('/tools/run-sql', { state: preset });
    };
    const date = (value: string | null | undefined) => value ? new Date(value).toLocaleString() : t('never');

    return (
        <ToolPage tool="health" kinds={[SourceTaskKind.Maintain]}>
            <div className="flex flex-wrap items-end gap-4">
                <ConnectionPicker connections={connections} value={side.ConnectionId} onChange={(id) => { setSide({ ConnectionId: id, Database: connections.profiles.find(profile => profile.Id === id)?.Database ?? '' }); }} label={t('connection')} />
                <DatabasePicker databases={databases} loading={listing} value={side.Database} onChange={(database) => { setSide({ ...side, Database: database }); }} label={t('database')} />
                <Button variant="outline" disabled={!health || loading} onClick={() => { void refetch(); }}>{t('refresh')}</Button>
            </div>
            <LockedNote locked={locked} />
            <ErrorNote message={error?.message ?? listError} />
            {loading && !health && <Loading />}
            {health && (
                <>
                    <div className="flex flex-wrap gap-3" data-testid="health-figures">
                        <Figure label={t('size')} value={formatBytes(health.Bytes)} />
                        <Figure label={t('needVacuum')} value={health.Tables.filter(table => table.NeedsVacuum).length} />
                        <Figure label={t('indexIssues')} value={health.Indexes.length} />
                        <Figure label={t('wraparound')} value={`${health.WraparoundPercent.toLocaleString(undefined, { maximumFractionDigits: 1 })}%`} warn={health.WraparoundPercent > 50} />
                    </div>
                    <Tabs defaultValue="tables">
                        <div className="overflow-x-auto">
                            <TabsList>
                                <TabsTrigger value="tables">{t('tabTables', { count: health.Tables.length })}</TabsTrigger>
                                <TabsTrigger value="indexes" data-testid="health-tab-indexes">{t('tabIndexes', { count: health.Indexes.length })}</TabsTrigger>
                                <TabsTrigger value="keys">{t('tabKeys', { count: health.ForeignKeys.length })}</TabsTrigger>
                                <TabsTrigger value="sequences">{t('tabSequences', { count: health.Sequences.length })}</TabsTrigger>
                            </TabsList>
                        </div>
                        <TabsContent value="tables" className="flex flex-col gap-3 pt-4">
                            <div className="flex flex-wrap gap-2">
                                <Button size="sm" variant="outline" disabled={locked || busy} onClick={() => { void maintain(SourceMaintenanceAction.Vacuum); }} data-testid="health-vacuum-all">{t('vacuumAll')}</Button>
                                <Button size="sm" variant="outline" disabled={locked || busy} onClick={() => { void maintain(SourceMaintenanceAction.Analyze); }}>{t('analyzeAll')}</Button>
                            </div>
                            <p className="text-xs text-muted-foreground">{t('vacuumHint')}</p>
                            <PlainTable testId="health-tables" headings={[{ key: 'table', label: t('table') }, { key: 'rows', label: t('rows'), right: true }, { key: 'size', label: t('size'), right: true }, { key: 'index', label: t('indexes'), right: true }, { key: 'dead', label: t('deadRows'), right: true }, { key: 'vacuum', label: t('lastVacuum') }, { key: 'analyze', label: t('lastAnalyze') }, { key: 'actions', label: <span className="sr-only">{t('actions')}</span> }]}>
                                {health.Tables.map(table => (
                                    <tr key={`${table.Schema}.${table.Name}`} data-testid="health-table">
                                        <td className={`break-all ${ph.mask}`}>{table.Schema}.{table.Name}{table.NeedsVacuum && <Badge className="ml-2" variant="destructive">{t('needsVacuum')}</Badge>}</td>
                                        <td className="text-right tabular-nums">~{table.Rows.toLocaleString()}</td>
                                        <td className="whitespace-nowrap text-right tabular-nums">{formatBytes(table.Bytes)}</td>
                                        <td className="whitespace-nowrap text-right tabular-nums">{formatBytes(table.IndexBytes)}</td>
                                        <td className="text-right tabular-nums">{table.DeadRows.toLocaleString()}</td>
                                        <td className="text-xs">{date(table.LastVacuum)}</td>
                                        <td className="text-xs">{date(table.LastAnalyze)}</td>
                                        <td>
                                            <div className="flex justify-end gap-2">
                                                <Button size="sm" variant="outline" disabled={locked || busy} onClick={() => { void maintain(SourceMaintenanceAction.Vacuum, table.Schema, table.Name); }}>VACUUM</Button>
                                                {table.IndexBytes > 0 && <Button size="sm" variant="outline" disabled={locked || busy} onClick={() => { void maintain(SourceMaintenanceAction.Reindex, table.Schema, table.Name); }} title={t('reindexHint')} data-testid="health-reindex">REINDEX</Button>}
                                            </div>
                                        </td>
                                    </tr>
                                ))}
                                {health.Tables.length === 0 && <tr><td colSpan={8} className="text-muted-foreground">{t('noTables')}</td></tr>}
                            </PlainTable>
                        </TabsContent>
                        <TabsContent value="indexes" className="flex flex-col gap-3 pt-4">
                            <Alert variant="info"><AlertDescription>{t('indexHint', { since: date(health.StatsSince) })}</AlertDescription></Alert>
                            {health.Indexes.length > 0 && (
                                <PlainTable testId="health-indexes" headings={[{ key: 'index', label: t('index') }, { key: 'size', label: t('size'), right: true }, { key: 'issue', label: t('issue') }, { key: 'fix', label: t('fix') }]}>
                                    {health.Indexes.map(index => (
                                        <tr key={`${index.Kind}.${index.Schema}.${index.Name}`} data-testid="health-index">
                                            <td><p className="break-all">{index.Schema}.{index.Name}</p><p className="break-all text-xs text-muted-foreground">{index.Table}</p></td>
                                            <td className="whitespace-nowrap text-right tabular-nums">{formatBytes(index.Bytes)}</td>
                                            <td>{index.Kind === SourceIndexIssueKind.Duplicate ? t('index.DUPLICATE', { twin: index.Twin }) : t(`index.${index.Kind}`)}</td>
                                            <td><FixButtons sql={index.Fix} onOpen={openFix} /></td>
                                        </tr>
                                    ))}
                                </PlainTable>
                            )}
                        </TabsContent>
                        <TabsContent value="keys" className="flex flex-col gap-3 pt-4">
                            <p className="text-sm text-muted-foreground">{health.ForeignKeys.length > 0 ? t('keysHint') : t('keysNone')}</p>
                            {health.ForeignKeys.length > 0 && (
                                <PlainTable headings={[{ key: 'table', label: t('table') }, { key: 'key', label: t('foreignKey') }, { key: 'fix', label: t('fix') }]}>
                                    {health.ForeignKeys.map(key => (
                                        <tr key={`${key.Schema}.${key.Table}.${key.Name}`}><td className="break-all">{key.Schema}.{key.Table}</td><td><p className="break-all">{key.Name}</p><p className="text-xs text-muted-foreground">{key.Columns.join(', ')}</p></td><td><FixButtons sql={key.Fix} onOpen={openFix} /></td></tr>
                                    ))}
                                </PlainTable>
                            )}
                        </TabsContent>
                        <TabsContent value="sequences" className="flex flex-col gap-3 pt-4">
                            <p className="text-sm text-muted-foreground">{health.Sequences.length > 0 ? t('sequencesHint') : t('sequencesNone')}</p>
                            {health.Sequences.length > 0 && (
                                <PlainTable headings={[{ key: 'sequence', label: t('sequence') }, { key: 'last', label: t('lastValue'), right: true }, { key: 'max', label: t('maxValue'), right: true }, { key: 'used', label: t('used'), right: true }]}>
                                    {health.Sequences.map(sequence => (
                                        <tr key={`${sequence.Schema}.${sequence.Name}`}><td className="break-all">{sequence.Schema}.{sequence.Name}</td><td className="text-right tabular-nums">{sequence.Last}</td><td className="text-right tabular-nums">{sequence.Max}</td><td className="text-right tabular-nums">{sequence.Percent.toLocaleString(undefined, { maximumFractionDigits: 1 })}%</td></tr>
                                    ))}
                                </PlainTable>
                            )}
                        </TabsContent>
                    </Tabs>
                </>
            )}
        </ToolPage>
    );
};
