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

import { Button, Checkbox, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@clidey/ux';
import type { SourceSyncTablesQuery } from '@graphql';
import { SourceSyncMaskKind } from '@graphql';
import type { FC } from 'react';
import { useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import type { TableOptions } from './sync-api';

/** A table of either side as the API returns it. */
export type SyncTable = SourceSyncTablesQuery['SourceSyncTables'][number];

const noMask = 'none';
const textMasks = [SourceSyncMaskKind.Email, SourceSyncMaskKind.Digits, SourceSyncMaskKind.Name, SourceSyncMaskKind.Hash];

/** Props for the options of one table. */
export type TableOptionsDialogProps = {
    table: SyncTable;
    value: TableOptions | undefined;
    /** Whether rows can be filtered here, which a relation-based copy does not allow. */
    allowFilter: boolean;
    onClose: () => void;
    onSave: (options: TableOptions | undefined) => void;
};

/** Chooses the columns, filter, and masks of one table. */
export const TableOptionsDialog: FC<TableOptionsDialogProps> = ({ table, value, allowFilter, onClose, onSave }) => {
    const { t } = useTranslation('pages/sync');
    const [where, setWhere] = useState(value?.Where ?? '');
    const [excluded, setExcluded] = useState<ReadonlySet<string>>(() => new Set(value?.Columns ? table.Columns.filter(column => !column.Key && !value.Columns?.includes(column.Name)).map(column => column.Name) : []));
    const [masks, setMasks] = useState<Record<string, SourceSyncMaskKind>>(() => Object.fromEntries((value?.Masks ?? []).map(mask => [mask.Column, mask.Kind])));

    const save = () => {
        const columns = excluded.size > 0 ? table.Columns.filter(column => !excluded.has(column.Name)).map(column => column.Name) : undefined;
        const chosenMasks = Object.entries(masks).filter(([column]) => !excluded.has(column)).map(([Column, Kind]) => ({ Column, Kind }));
        const filter = where.trim();
        onSave(columns || chosenMasks.length > 0 || filter
            ? { Columns: columns, Where: filter || undefined, Masks: chosenMasks.length > 0 ? chosenMasks : undefined }
            : undefined);
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="flex max-h-[85vh] flex-col sm:max-w-2xl" data-testid="sync-table-options">
                <DialogHeader>
                    <DialogTitle>{t('optionsTitle', { table: table.Id })}</DialogTitle>
                    <DialogDescription>{t('optionsDescription')}</DialogDescription>
                </DialogHeader>
                {allowFilter && (
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="sync-where">{t('filterLabel')}</Label>
                        <Input id="sync-where" className="font-mono" value={where} disabled={!table.Keyed} onChange={(event) => { setWhere(event.target.value); }} placeholder="created_at >= '2026-01-01'" spellCheck={false} data-testid="sync-where" />
                        {!table.Keyed && <p className="text-xs text-muted-foreground">{t('note.filterNeedsKey')}</p>}
                    </div>
                )}
                <div className="min-h-0 flex-1 overflow-y-auto rounded-md border border-border">
                    <ul>
                        {table.Columns.map(column => {
                            const kinds = [...(column.Text ? textMasks : []), ...(column.Nullable ? [SourceSyncMaskKind.Null] : [])];
                            return (
                                <li key={column.Name} className="flex items-center gap-3 border-b border-border px-3 py-1.5 text-sm last:border-b-0">
                                    <Checkbox
                                        checked={!excluded.has(column.Name)}
                                        disabled={column.Key}
                                        onCheckedChange={(on) => {
                                            setExcluded(current => {
                                                const next = new Set(current);
                                                if (on === true) next.delete(column.Name);
                                                else next.add(column.Name);
                                                return next;
                                            });
                                        }}
                                        aria-label={t('includeColumn', { column: column.Name })}
                                    />
                                    <span className="min-w-0 flex-1 truncate" title={column.Name}>{column.Name}</span>
                                    <span className="max-w-40 truncate font-mono text-xs text-muted-foreground" title={column.Type}>{column.Type}</span>
                                    <Select
                                        value={masks[column.Name] ?? noMask}
                                        disabled={column.Key || kinds.length === 0 || excluded.has(column.Name)}
                                        onValueChange={(kind) => {
                                            setMasks(current => {
                                                const next = Object.fromEntries(Object.entries(current).filter(([name]) => name !== column.Name));
                                                return kind === noMask ? next : { ...next, [column.Name]: kind as SourceSyncMaskKind };
                                            });
                                        }}
                                    >
                                        <SelectTrigger size="sm" className="w-40" aria-label={t('maskOf', { column: column.Name })}><SelectValue /></SelectTrigger>
                                        <SelectContent>
                                            <SelectItem value={noMask}>{t('mask.none')}</SelectItem>
                                            {kinds.map(kind => <SelectItem key={kind} value={kind}>{t(`mask.${kind}`)}</SelectItem>)}
                                        </SelectContent>
                                    </Select>
                                </li>
                            );
                        })}
                    </ul>
                </div>
                <p className="text-xs text-muted-foreground">{t('maskHint')}</p>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('cancel')}</Button>
                    <Button onClick={save} data-testid="sync-options-save">{t('save')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};
