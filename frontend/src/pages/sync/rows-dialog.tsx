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

/* oxlint-disable react/no-array-index-key -- compared rows have no identity and never reorder. */
import { useQuery } from '@apollo/client/react';
import { Alert, AlertDescription, Button, cn, Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@clidey/ux';
import { SourceSyncChange, SourceSyncRowDifferencesDocument } from '@graphql';
import type { FC } from 'react';
import { useState } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';

const Value: FC<{ value: string | null | undefined; className?: string }> = ({ value, className }) => (
    <span className={cn('break-all font-mono', value == null && 'italic text-muted-foreground', className)}>{value ?? 'NULL'}</span>
);

/** Shows the differing rows of one compared table, source next to target. */
export const RowsDialog: FC<{ jobId: string; ordinal: number; table: string; onClose: () => void }> = ({ jobId, ordinal, table, onClose }) => {
    const { t } = useTranslation('pages/sync');
    const [after, setAfter] = useState<string>();
    const { data, loading, error } = useQuery(SourceSyncRowDifferencesDocument, { variables: { id: jobId, table: ordinal, after }, fetchPolicy: 'network-only' });
    const page = data?.SourceSyncRowDifferences;

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="flex max-h-[85vh] flex-col sm:max-w-5xl" data-testid="sync-rows">
                <DialogHeader>
                    <DialogTitle>{t('rowsTitle', { table })}</DialogTitle>
                    <DialogDescription>{t('rowsDescription')}</DialogDescription>
                </DialogHeader>
                {error && <Alert variant="destructive"><AlertDescription>{error.message}</AlertDescription></Alert>}
                {loading && <Loading />}
                {page && (
                    <div className="min-h-0 flex-1 overflow-auto rounded-md border border-border">
                        <table className="w-full border-separate border-spacing-0 text-left text-xs">
                            <thead>
                                <tr>{[t('changeLabel'), t('key'), t('values')].map(label => <th key={label} scope="col" className="sticky top-0 border-b border-border bg-background px-3 py-2 font-medium">{label}</th>)}</tr>
                            </thead>
                            <tbody>
                                {page.Rows.map((row, index) => {
                                    const values = row.Source ?? row.Target ?? [];
                                    const columns = page.Columns.map((name, position) => ({ name, position })).filter(({ name, position }) => row.Change === SourceSyncChange.Alter
                                        ? row.Source?.[position] !== row.Target?.[position]
                                        : !page.Key.includes(name));
                                    return (
                                        <tr key={index} className="align-top" data-testid="sync-row">
                                            <td className="whitespace-nowrap border-b border-border/50 px-3 py-2">{t(`rowChange.${row.Change}`)}</td>
                                            <td className="border-b border-border/50 px-3 py-2">{page.Key.map(name => <div key={name}><span className="text-muted-foreground">{name}: </span><Value value={values[page.Columns.indexOf(name)]} /></div>)}</td>
                                            <td className="border-b border-border/50 px-3 py-2">
                                                <div className={cn('flex gap-x-4 gap-y-1', row.Change === SourceSyncChange.Alter ? 'flex-col' : 'flex-wrap')}>
                                                    {columns.map(({ name, position }) => (
                                                        <div key={name}>
                                                            <span className="text-muted-foreground">{name}: </span>
                                                            {row.Change === SourceSyncChange.Alter
                                                                ? <><Value value={row.Target?.[position]} className="text-red-600 line-through dark:text-red-400" />{' → '}<Value value={row.Source?.[position]} className="text-green-600 dark:text-green-400" /></>
                                                                : <Value value={values[position]} />}
                                                        </div>
                                                    ))}
                                                </div>
                                            </td>
                                        </tr>
                                    );
                                })}
                            </tbody>
                        </table>
                        {page.Rows.length === 0 && <p className="p-3 text-sm text-muted-foreground">{t('rowsNone')}</p>}
                    </div>
                )}
                {(after ?? page?.Next) && (
                    <div className="flex justify-end gap-2">
                        {after && <Button size="sm" variant="outline" disabled={loading} onClick={() => { setAfter(undefined); }}>{t('firstRows')}</Button>}
                        <Button size="sm" variant="outline" disabled={loading || !page?.Next} onClick={() => { setAfter(page?.Next ?? undefined); }} data-testid="sync-next-rows">{t('nextRows')}</Button>
                    </div>
                )}
            </DialogContent>
        </Dialog>
    );
};
