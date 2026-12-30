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

/* oxlint-disable react/no-array-index-key -- relations being typed have no identity and never reorder. */
import { Button, IconClose, IconPlus, Input, Label, SearchSelect } from '@clidey/ux';
import type { SourceSyncRelationInput, SourceSyncSubsetInput } from '@graphql';
import type { FC } from 'react';
import { useMemo } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import type { SyncTable } from './table-options-dialog';

const maxDepth = 5;

/** Props for choosing rows together with their relations. */
export type SubsetFormProps = {
    tables: SyncTable[];
    value: SourceSyncSubsetInput;
    onChange: (value: SourceSyncSubsetInput) => void;
};

/** Reports whether every relation names a column on both sides. */
export function isSubsetComplete(subset: SourceSyncSubsetInput): boolean {
    return Boolean(subset.Table && subset.Where.trim())
        && (subset.Relations ?? []).every(relation => relation.Table && relation.RefTable && relation.Columns[0] && relation.RefColumns[0]);
}

/** Chooses rows of one table and how far related rows come along. */
export const SubsetForm: FC<SubsetFormProps> = ({ tables, value, onChange }) => {
    const { t } = useTranslation('pages/sync');
    const usable = useMemo(() => tables.filter(table => table.InSource), [tables]);
    const byId = useMemo(() => new Map(usable.map(table => [table.Id, table])), [usable]);
    const tableOptions = useMemo(() => usable.map(table => ({ value: table.Id, label: table.Id })), [usable]);
    const idOf = (schema: string, name: string) => usable.find(table => table.Schema === schema && table.Name === name)?.Id;
    const columnsOf = (id: string | undefined) => (byId.get(id ?? '')?.Columns ?? []).map(column => ({ value: column.Name, label: column.Name }));
    const relationList = [value.Relations ?? []].flat();

    const setRelation = (index: number, change: Partial<SourceSyncRelationInput>) => {
        onChange({ ...value, Relations: relationList.map((relation, position) => position === index ? { ...relation, ...change } : relation) });
    };

    return (
        <div className="flex flex-col gap-4 rounded-md border border-border p-4" data-testid="sync-subset">
            <p className="text-sm text-muted-foreground">{t('subsetHint')}</p>
            <div className="grid gap-4 md:grid-cols-[1fr_1fr_8rem]">
                <div className="flex flex-col gap-2">
                    <Label>{t('subsetTable')}</Label>
                    <SearchSelect
                        options={tableOptions}
                        value={idOf(value.Schema, value.Table)}
                        onChange={(id) => { const table = byId.get(id); if (table) onChange({ ...value, Schema: table.Schema, Table: table.Name }); }}
                        placeholder={t('chooseTable')}
                        buttonClassName="w-full"
                        buttonProps={{ 'data-testid': 'sync-subset-table', 'aria-label': t('subsetTable') }}
                    />
                </div>
                <div className="flex flex-col gap-2">
                    <Label htmlFor="sync-subset-where">{t('subsetWhere')}</Label>
                    <Input id="sync-subset-where" className="font-mono" value={value.Where} onChange={(event) => { onChange({ ...value, Where: event.target.value }); }} placeholder="id = 42" spellCheck={false} data-testid="sync-subset-where" />
                </div>
                <div className="flex flex-col gap-2">
                    <Label htmlFor="sync-subset-depth">{t('subsetDepth')}</Label>
                    <Input
                        id="sync-subset-depth"
                        type="number"
                        min={0}
                        max={maxDepth}
                        value={value.ChildDepth}
                        onChange={(event) => { onChange({ ...value, ChildDepth: Math.min(maxDepth, Math.max(0, Math.trunc(Number(event.target.value)))) }); }}
                    />
                </div>
            </div>
            <p className="text-xs text-muted-foreground">{t('subsetDepthHint')}</p>
            <div className="flex flex-col gap-2">
                <div className="flex items-center gap-3">
                    <h4 className="text-sm font-medium">{t('relations')}</h4>
                    <Button
                        variant="outline"
                        size="sm"
                        onClick={() => { onChange({ ...value, Relations: [...relationList, { Schema: '', Table: '', Columns: [], RefSchema: '', RefTable: '', RefColumns: [] }] }); }}
                        data-testid="sync-add-relation"
                    >
                        <IconPlus className="size-3" />{t('addRelation')}
                    </Button>
                </div>
                <p className="text-xs text-muted-foreground">{t('relationsHint')}</p>
                {relationList.map((relation, index) => {
                    const child = idOf(relation.Schema, relation.Table);
                    const parent = idOf(relation.RefSchema, relation.RefTable);
                    return (
                        <div key={index} className="flex flex-wrap items-center gap-2" data-testid="sync-relation">
                            <SearchSelect className="min-w-0 flex-1 basis-36" options={tableOptions} value={child} placeholder={t('chooseTable')} buttonClassName="w-full" buttonProps={{ 'aria-label': t('relationTable') }}
                                onChange={(id) => { const table = byId.get(id); if (table) setRelation(index, { Schema: table.Schema, Table: table.Name, Columns: [] }); }} />
                            <SearchSelect className="min-w-0 flex-1 basis-28" options={columnsOf(child)} value={relation.Columns[0]} placeholder={t('chooseColumn')} buttonClassName="w-full" buttonProps={{ 'aria-label': t('relationColumn') }}
                                onChange={(column) => { if (column) setRelation(index, { Columns: [column] }); }} />
                            <span className="text-xs text-muted-foreground">{t('refersTo')}</span>
                            <SearchSelect className="min-w-0 flex-1 basis-36" options={tableOptions} value={parent} placeholder={t('chooseTable')} buttonClassName="w-full" buttonProps={{ 'aria-label': t('relationRefTable') }}
                                onChange={(id) => { const table = byId.get(id); if (table) setRelation(index, { RefSchema: table.Schema, RefTable: table.Name, RefColumns: [] }); }} />
                            <SearchSelect className="min-w-0 flex-1 basis-28" options={columnsOf(parent)} value={relation.RefColumns[0]} placeholder={t('chooseColumn')} buttonClassName="w-full" buttonProps={{ 'aria-label': t('relationRefColumn') }}
                                onChange={(column) => { if (column) setRelation(index, { RefColumns: [column] }); }} />
                            <Button variant="ghost" size="icon" aria-label={t('remove')} onClick={() => { onChange({ ...value, Relations: relationList.filter((_, position) => position !== index) }); }}><IconClose className="size-4" /></Button>
                        </div>
                    );
                })}
            </div>
        </div>
    );
};
