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
import { Alert, AlertDescription, Badge, Button, Checkbox, IconSettings, SearchInput, Tabs, TabsList, TabsTrigger } from '@clidey/ux';
import type { SourceSyncRequestInput } from '@graphql';
import { SourceSyncPlanDocument, SourceSyncTablesDocument, SourceSyncTriggerPolicy, StartSourceSyncDocument } from '@graphql';
import type { FC } from 'react';
import { useMemo, useState } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import type { SyncPlan } from './plan-dialog';
import { PlanDialog } from './plan-dialog';
import { isSubsetComplete, SubsetForm } from './subset-form';
import type { DataSetup, SyncSides } from './sync-api';
import { errorMessage, formatBytes, insertOnly } from './sync-api';
import type { SyncTable } from './table-options-dialog';
import { TableOptionsDialog } from './table-options-dialog';

const pageSize = 200;

/** Props for the data comparison. */
export type DataTabProps = {
    sides: SyncSides;
    targetLocked: boolean;
    setup: DataSetup;
    onSetupChange: (setup: DataSetup) => void;
    onStarted: (jobId: string) => void;
};

/** Chooses tables or rows and compares, copies, or samples them. */
export const DataTab: FC<DataTabProps> = ({ sides, targetLocked, setup, onSetupChange, onStarted }) => {
    const { t } = useTranslation('pages/sync');
    const { data, loading, error: tablesError, refetch } = useQuery(SourceSyncTablesDocument, { variables: sides, fetchPolicy: 'network-only' });
    const [startSync, starting] = useMutation(StartSourceSyncDocument);
    const [loadPlan, planning] = useLazyQuery(SourceSyncPlanDocument, { fetchPolicy: 'network-only' });
    const [search, setSearch] = useState('');
    const [shown, setShown] = useState(pageSize);
    const [editing, setEditing] = useState<SyncTable>();
    const [plan, setPlan] = useState<SyncPlan>();
    const [error, setError] = useState('');

    const tables = useMemo(() => data?.SourceSyncTables ?? [], [data]);
    const visible = useMemo(() => {
        const term = search.trim().toLowerCase();
        return tables.filter(table => table.Id.toLowerCase().includes(term));
    }, [search, tables]);
    const selected = useMemo(() => new Set(setup.selected), [setup.selected]);
    const selectable = visible.filter(table => table.InSource);
    const chosen = tables.filter(table => table.InSource && selected.has(table.Id));
    const missing = chosen.filter(table => !table.InTarget);
    const allSelected = selectable.length > 0 && selectable.every(table => selected.has(table.Id));

    const toggle = (ids: string[], on: boolean) => {
        const next = new Set(setup.selected);
        for (const id of ids) {
            if (on) next.add(id);
            else next.delete(id);
        }
        onSetupChange({ ...setup, selected: [...next] });
    };

    const estimate = (rows: number) => rows < 0 ? t('notCounted') : t('about', { value: rows.toLocaleString() });
    const requestFor = (table: SyncTable) => ({ Schema: table.Schema, Name: table.Name, ...setup.options[table.Id] });

    const compare = async () => {
        setError('');
        const request: SourceSyncRequestInput = setup.mode === 'subset'
            ? { Subset: setup.subset, Tables: tables.filter(table => setup.options[table.Id]).map(table => ({ ...requestFor(table), Where: undefined })) }
            : { Tables: chosen.map(requestFor) };
        try {
            const { data: started } = await startSync({ variables: { ...sides, request } });
            if (started) onStarted(started.StartSourceSync.Id);
        } catch (startError) {
            setError(errorMessage(startError));
        }
    };

    const previewCopy = async (extra: string[] = []) => {
        setError('');
        try {
            const { data: planned, error: planError } = await loadPlan({ variables: { ...sides, items: extra, copyTables: missing.map(table => table.Id) } });
            if (planError) throw planError;
            setPlan(planned?.SourceSyncPlan);
        } catch (planError) {
            setPlan(undefined);
            setError(errorMessage(planError));
        }
    };

    const copyRequest = plan && {
        // New tables cannot have effects yet, but parents that already exist may have triggers.
        Write: { ...insertOnly, Triggers: SourceSyncTriggerPolicy.Skip },
        Tables: tables.filter(table => plan.Tables.includes(table.Id)).map(requestFor),
    };

    if (loading) return <Loading hideText={false} loadingText={t('loadingTables')} />;
    if (tablesError) {
        return (
            <Alert variant="destructive" data-testid="sync-error">
                <AlertDescription>
                    <p>{tablesError.message}</p>
                    <Button size="sm" variant="outline" className="mt-2" onClick={() => { void refetch(); }}>{t('retry')}</Button>
                </AlertDescription>
            </Alert>
        );
    }

    return (
        <div className="flex flex-col gap-4">
            <div className="flex flex-wrap items-center gap-2">
                <Tabs value={setup.mode} onValueChange={(mode) => { onSetupChange({ ...setup, mode: mode as DataSetup['mode'] }); }}>
                    <TabsList>
                        <TabsTrigger value="tables">{t('modeTables')}</TabsTrigger>
                        <TabsTrigger value="subset" data-testid="sync-mode-subset">{t('modeSubset')}</TabsTrigger>
                    </TabsList>
                </Tabs>
                <SearchInput className="w-56" value={search} onChange={(event) => { setSearch(event.target.value); setShown(pageSize); }} placeholder={t('searchTables')} aria-label={t('searchTables')} data-testid="sync-search-tables" />
                <div className="ml-auto flex gap-2">
                    {setup.mode === 'tables' && missing.length > 0 && (
                        <Button variant="outline" disabled={planning.loading} onClick={() => { void previewCopy(); }} data-testid="sync-copy-tables">{t('copyTables', { count: missing.length })}</Button>
                    )}
                    <Button
                        disabled={starting.loading || (setup.mode === 'tables' ? chosen.length === missing.length : !isSubsetComplete(setup.subset))}
                        onClick={() => { void compare(); }}
                        data-testid="sync-compare-data"
                    >
                        {setup.mode === 'tables' ? t('compareTables', { count: chosen.length }) : t('compareSubset')}
                    </Button>
                </div>
            </div>
            {error && <Alert variant="destructive" data-testid="sync-error"><AlertDescription>{error}</AlertDescription></Alert>}
            {setup.mode === 'subset' && <SubsetForm tables={tables} value={setup.subset} onChange={(subset) => { onSetupChange({ ...setup, subset }); }} />}
            {setup.mode === 'subset' && <p className="text-sm text-muted-foreground">{t('subsetOptionsHint')}</p>}
            {tables.length === 0 ? <p className="text-sm text-muted-foreground">{t('noTables')}</p> : (
                <div className="overflow-x-auto rounded-md border border-border" data-testid="sync-tables">
                    <table className="w-full text-left text-sm">
                        <thead className="text-xs text-muted-foreground">
                            <tr className="border-b border-border">
                                {setup.mode === 'tables' && (
                                    <th scope="col" className="w-10 px-3 py-2">
                                        <Checkbox checked={allSelected} onCheckedChange={(on) => { toggle(selectable.map(table => table.Id), on === true); }} aria-label={t('selectAllTables')} />
                                    </th>
                                )}
                                <th scope="col" className="px-3 py-2 font-medium">{t('table')}</th>
                                <th scope="col" className="px-3 py-2 text-right font-medium">{t('sourceRows')}</th>
                                <th scope="col" className="px-3 py-2 text-right font-medium">{t('targetRows')}</th>
                                <th scope="col" className="px-3 py-2 text-right font-medium">{t('size')}</th>
                                <th scope="col" className="px-3 py-2"><span className="sr-only">{t('options')}</span></th>
                            </tr>
                        </thead>
                        <tbody>
                            {visible.slice(0, shown).map(table => {
                                const options = setup.options[table.Id];
                                return (
                                    <tr key={table.Id} className="border-b border-border last:border-b-0" data-testid="sync-table" data-table={table.Id}>
                                        {setup.mode === 'tables' && (
                                            <td className="px-3 py-1.5">
                                                <Checkbox checked={table.InSource && selected.has(table.Id)} disabled={!table.InSource} onCheckedChange={(on) => { toggle([table.Id], on === true); }} aria-label={t('selectObject', { name: table.Id })} />
                                            </td>
                                        )}
                                        <td className="px-3 py-1.5">
                                            <div className="flex flex-wrap items-center gap-2">
                                                <span className="break-all">{table.Id}</span>
                                                {!table.InTarget && <Badge variant="outline">{t('notInTarget')}</Badge>}
                                                {!table.InSource && <Badge variant="outline">{t('notInSource')}</Badge>}
                                                {!table.Keyed && <Badge variant="outline" title={t('note.noKey')}>{t('noKey')}</Badge>}
                                                {table.Triggers.length > 0 && <Badge variant="outline" title={table.Triggers.join(', ')}>{t('triggerCount', { count: table.Triggers.length })}</Badge>}
                                                {options?.Where && setup.mode === 'tables' && <Badge variant="secondary" title={options.Where}>{t('filtered')}</Badge>}
                                                {options?.Columns && <Badge variant="secondary">{t('someColumns')}</Badge>}
                                                {options?.Masks && <Badge variant="secondary">{t('masked')}</Badge>}
                                            </div>
                                        </td>
                                        <td className="px-3 py-1.5 text-right tabular-nums">{table.InSource ? estimate(table.SourceRows) : '–'}</td>
                                        <td className="px-3 py-1.5 text-right tabular-nums">{table.InTarget ? estimate(table.TargetRows) : '–'}</td>
                                        <td className="px-3 py-1.5 text-right tabular-nums">{table.InSource ? formatBytes(table.SourceBytes) : '–'}</td>
                                        <td className="px-3 py-1.5 text-right">
                                            {table.InSource && <Button variant="ghost" size="icon" onClick={() => { setEditing(table); }} aria-label={t('optionsOf', { table: table.Id })} data-testid="sync-table-options-button"><IconSettings className="size-4" /></Button>}
                                        </td>
                                    </tr>
                                );
                            })}
                        </tbody>
                    </table>
                    {visible.length > shown && (
                        <Button variant="ghost" className="w-full" onClick={() => { setShown(count => count + pageSize); }}>{t('showMore', { count: visible.length - shown })}</Button>
                    )}
                </div>
            )}
            {editing && (
                <TableOptionsDialog
                    table={editing}
                    value={setup.options[editing.Id]}
                    allowFilter={setup.mode === 'tables'}
                    onClose={() => { setEditing(undefined); }}
                    onSave={(options) => {
                        const others = Object.fromEntries(Object.entries(setup.options).filter(([id]) => id !== editing.Id));
                        onSetupChange({
                            ...setup,
                            options: options ? { ...others, [editing.Id]: options } : others,
                            selected: setup.mode === 'tables' && options ? [...new Set([...setup.selected, editing.Id])] : setup.selected,
                        });
                        setEditing(undefined);
                    }}
                />
            )}
            {plan && copyRequest && (
                <PlanDialog
                    plan={plan}
                    sides={sides}
                    targetLocked={targetLocked}
                    request={copyRequest}
                    onAddItems={(items) => { void previewCopy(items); }}
                    onClose={() => { setPlan(undefined); }}
                    onStarted={onStarted}
                />
            )}
        </div>
    );
};
