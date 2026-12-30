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

import { useLazyQuery } from '@apollo/client/react';
import { Alert, AlertDescription, Badge, Button, Checkbox, cn, IconChevronRight, SearchInput, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@clidey/ux';
import type { SourceSyncDifferencesQuery } from '@graphql';
import { SourceSyncChange, SourceSyncDifferencesDocument, SourceSyncPlanDocument } from '@graphql';
import type { FC } from 'react';
import { useMemo, useState } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import type { SyncPlan } from './plan-dialog';
import { PlanDialog } from './plan-dialog';
import type { SyncSides } from './sync-api';
import { errorMessage } from './sync-api';

type Difference = SourceSyncDifferencesQuery['SourceSyncDifferences'][number];

const pageSize = 200;
const allKinds = 'all';

const changeStyles: Record<SourceSyncChange, string> = {
    [SourceSyncChange.Create]: 'text-green-600 dark:text-green-400',
    [SourceSyncChange.Alter]: 'text-amber-600 dark:text-amber-400',
    [SourceSyncChange.Drop]: 'text-red-600 dark:text-red-400',
};

function qualifiedName(difference: Difference): string {
    if (difference.Table) return `${difference.Table.replace(/^[a-z]+:/, '')} › ${difference.Name}`;
    return difference.Schema ? `${difference.Schema}.${difference.Name}` : difference.Name;
}

/** Props for the structure comparison. */
export type StructureTabProps = { sides: SyncSides; targetLocked: boolean; onStarted: (jobId: string) => void };

/** Compares the structure of both databases and applies the chosen differences. */
export const StructureTab: FC<StructureTabProps> = ({ sides, targetLocked, onStarted }) => {
    const { t } = useTranslation('pages/sync');
    const [compare, comparison] = useLazyQuery(SourceSyncDifferencesDocument, { fetchPolicy: 'network-only' });
    const [loadPlan, planning] = useLazyQuery(SourceSyncPlanDocument, { fetchPolicy: 'network-only' });
    const [differences, setDifferences] = useState<Difference[]>();
    const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
    const [expanded, setExpanded] = useState<string>();
    const [kind, setKind] = useState(allKinds);
    const [search, setSearch] = useState('');
    const [shown, setShown] = useState(pageSize);
    const [plan, setPlan] = useState<SyncPlan>();
    const [error, setError] = useState('');

    const kinds = useMemo(() => [...new Set(differences?.map(difference => difference.Kind))].sort(), [differences]);
    const visible = useMemo(() => {
        const term = search.trim().toLowerCase();
        return (differences ?? []).filter(difference => (kind === allKinds || difference.Kind === kind) && qualifiedName(difference).toLowerCase().includes(term));
    }, [differences, kind, search]);
    const selectable = visible.filter(difference => !difference.Manual);
    const allSelected = selectable.length > 0 && selectable.every(difference => selected.has(difference.Id));

    const runCompare = async () => {
        setError('');
        try {
            const { data, error: queryError } = await compare({ variables: sides });
            if (queryError) throw queryError;
            const found = data?.SourceSyncDifferences ?? [];
            setDifferences(found);
            // Drops are never chosen for the user.
            setSelected(new Set(found.filter(difference => !difference.Manual && difference.Change !== SourceSyncChange.Drop).map(difference => difference.Id)));
            setShown(pageSize);
        } catch (compareError) {
            setError(errorMessage(compareError));
        }
    };

    const preview = async (items: string[]) => {
        setError('');
        try {
            const { data, error: queryError } = await loadPlan({ variables: { ...sides, items } });
            if (queryError) throw queryError;
            setPlan(data?.SourceSyncPlan);
        } catch (planError) {
            setPlan(undefined);
            setError(errorMessage(planError));
        }
    };

    const toggle = (ids: string[], on: boolean) => {
        setSelected(current => {
            const next = new Set(current);
            for (const id of ids) {
                if (on) next.add(id);
                else next.delete(id);
            }
            return next;
        });
    };

    return (
        <div className="flex flex-col gap-4">
            <div className="flex flex-wrap items-center gap-2">
                <Button onClick={() => { void runCompare(); }} disabled={comparison.loading} data-testid="sync-compare-structure">{t('compareStructure')}</Button>
                {differences && differences.length > 0 && (
                    <>
                        <Select value={kind} onValueChange={(value) => { setKind(value); setShown(pageSize); }}>
                            <SelectTrigger className="w-44" aria-label={t('filterKind')}><SelectValue /></SelectTrigger>
                            <SelectContent>
                                <SelectItem value={allKinds}>{t('kind.all')}</SelectItem>
                                {kinds.map(name => <SelectItem key={name} value={name}>{t(`kind.${name}`)}</SelectItem>)}
                            </SelectContent>
                        </Select>
                        <SearchInput className="w-56" value={search} onChange={(event) => { setSearch(event.target.value); setShown(pageSize); }} placeholder={t('searchObjects')} aria-label={t('searchObjects')} />
                        <Button className="ml-auto" disabled={selected.size === 0 || planning.loading} onClick={() => { void preview([...selected]); }} data-testid="sync-preview-structure">
                            {t('previewSql', { count: selected.size })}
                        </Button>
                    </>
                )}
            </div>
            {error && <Alert variant="destructive" data-testid="sync-error"><AlertDescription>{error}</AlertDescription></Alert>}
            {comparison.loading && <Loading hideText={false} loadingText={t('comparingStructure')} />}
            {!comparison.loading && !differences && <p className="text-sm text-muted-foreground">{t('structureHint')}</p>}
            {!comparison.loading && differences?.length === 0 && <Alert variant="success" data-testid="sync-structure-same"><AlertDescription>{t('structureSame')}</AlertDescription></Alert>}
            {!comparison.loading && differences && differences.length > 0 && (
                <div className="rounded-md border border-border" data-testid="sync-differences">
                    <label className="flex items-center gap-3 border-b border-border px-3 py-2 text-sm">
                        <Checkbox checked={allSelected} disabled={selectable.length === 0} onCheckedChange={(on) => { toggle(selectable.map(difference => difference.Id), on === true); }} data-testid="sync-select-all" />
                        {t('differenceCount', { count: visible.length })}
                    </label>
                    <ul>
                        {visible.slice(0, shown).map(difference => {
                            const name = qualifiedName(difference);
                            const open = expanded === difference.Id;
                            return (
                                <li key={difference.Id} className="border-b border-border last:border-b-0" data-testid="sync-difference">
                                    <div className="flex items-center gap-3 px-3 py-1.5 text-sm">
                                        <Checkbox
                                            checked={selected.has(difference.Id)}
                                            disabled={Boolean(difference.Manual)}
                                            onCheckedChange={(on) => { toggle([difference.Id], on === true); }}
                                            aria-label={t('selectObject', { name })}
                                        />
                                        <button type="button" className="flex min-w-0 flex-1 cursor-pointer items-center gap-3 text-left" aria-expanded={open} onClick={() => { setExpanded(open ? undefined : difference.Id); }}>
                                            <IconChevronRight className={cn('size-3 shrink-0 transition-transform', open && 'rotate-90')} />
                                            <span className={cn('w-16 shrink-0 text-xs font-medium', changeStyles[difference.Change])}>{t(`change.${difference.Change}`)}</span>
                                            <span className="w-24 shrink-0 text-xs text-muted-foreground">{t(`kind.${difference.Kind}`)}</span>
                                            <span className="min-w-0 flex-1 truncate" title={name}>{name}</span>
                                            {difference.Manual && <Badge variant="outline">{t('reportOnly')}</Badge>}
                                        </button>
                                    </div>
                                    {open && (
                                        <div className="grid gap-3 px-3 pb-3 md:grid-cols-2">
                                            {difference.Manual && <p className="text-xs text-muted-foreground md:col-span-2">{t(`manual.${difference.Manual}`)}</p>}
                                            {[{ label: t('source'), text: difference.Source }, { label: t('target'), text: difference.Target }].map(side => (
                                                <div key={side.label} className="min-w-0">
                                                    <h4 className="mb-1 text-xs font-medium text-muted-foreground">{side.label}</h4>
                                                    <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-words rounded bg-muted/50 p-2 font-mono text-xs">{side.text || t('absent')}</pre>
                                                </div>
                                            ))}
                                        </div>
                                    )}
                                </li>
                            );
                        })}
                    </ul>
                    {visible.length > shown && (
                        <Button variant="ghost" className="w-full" onClick={() => { setShown(count => count + pageSize); }}>{t('showMore', { count: visible.length - shown })}</Button>
                    )}
                </div>
            )}
            {plan && (
                <PlanDialog
                    plan={plan}
                    sides={sides}
                    targetLocked={targetLocked}
                    onAddItems={(items) => { toggle(items, true); void preview([...new Set([...selected, ...items])]); }}
                    onClose={() => { setPlan(undefined); }}
                    onStarted={onStarted}
                />
            )}
        </div>
    );
};
