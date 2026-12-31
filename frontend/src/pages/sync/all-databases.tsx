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

import { Badge, Button, Checkbox, Input, SearchSelect } from '@clidey/ux';
import { SourceTaskKind } from '@graphql';
import type { FC } from 'react';
import { useMemo, useState } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import { Confirmation, ErrorNote, PlainTable } from '@/pages/tools/parts';
import type { SyncChoices } from '@/pages/tools/sync-options';
import { safeChoices, syncInput, SyncOptions, syncWrites } from '@/pages/tools/sync-options';
import { RecentTasks } from '@/pages/tools/tool-page';
import { startTask, useDatabases } from '@/pages/tools/tools-api';
import { ph } from '@/utils/privacy';
import { errorMessage, formatBytes } from './sync-api';

/** Props for syncing all databases. */
export type AllDatabasesProps = { fromId: string; toId: string; targetLocked: boolean; onStarted: (taskId: string) => void; showRecent: boolean };

/** Pairs the databases of two servers by name and compares or syncs them together. */
export const AllDatabases: FC<AllDatabasesProps> = ({ fromId, toId, targetLocked, onStarted, showRecent }) => {
    const { t } = useTranslation('pages/tools');
    const sources = useDatabases(fromId);
    const targets = useDatabases(toId);
    const [excluded, setExcluded] = useState<ReadonlySet<string>>(new Set());
    const [renamed, setRenamed] = useState<ReadonlyMap<string, string>>(new Map());
    const [search, setSearch] = useState('');
    const [choices, setChoices] = useState<SyncChoices>(safeChoices);
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    const existing = useMemo(() => new Map(targets.databases.map(database => [database.Name, database])), [targets.databases]);
    const pairs = sources.databases.map((source) => {
        const target = renamed.get(source.Name) ?? source.Name;
        const found = existing.get(target);
        const usable = source.CanAccess && (!found || found.CanAccess);
        return { source, target, create: !found, usable, selected: usable && !excluded.has(source.Name) };
    });
    const selected = pairs.filter(pair => pair.selected);
    const shown = pairs.filter(pair => pair.source.Name.toLowerCase().includes(search.trim().toLowerCase()));
    const paired = new Set(pairs.map(pair => pair.target));
    const onlyInTarget = targets.databases.filter(database => !paired.has(database.Name));
    const twice = selected.length !== new Set(selected.map(pair => pair.target)).size;
    const expected = selected.length === 1 ? selected[0].target : String(selected.length);
    const mustConfirm = choices.remove;

    const setMany = (names: string[], on: boolean) => {
        const next = new Set(excluded);
        for (const name of names) {
            if (on) next.delete(name);
            else next.add(name);
        }
        setExcluded(next);
        setConfirmation('');
    };

    const start = async (write: boolean) => {
        setBusy(true);
        setError('');
        try {
            onStarted(await startTask({
                Kind: SourceTaskKind.Sync, TargetConnectionId: toId, Confirmation: write && mustConfirm ? confirmation : undefined,
                Items: selected.map(pair => ({ ConnectionId: fromId, Database: pair.source.Name, Target: pair.target, Create: pair.create })),
                ...(write ? syncInput(choices) : {}),
            }));
        } catch (failure) {
            setError(errorMessage(failure));
        } finally {
            setBusy(false);
        }
    };

    if (sources.loading || targets.loading) return <Loading />;
    const listError = sources.error || targets.error;
    if (listError) return <ErrorNote message={listError} />;
    return (
        <div className="flex flex-col gap-5" data-testid="sync-all">
            <div className="flex flex-wrap items-center gap-3">
                <Input className="w-full sm:w-72" value={search} onChange={(event) => { setSearch(event.target.value); }} placeholder={t('searchDatabases')} aria-label={t('searchDatabases')} data-testid="sync-all-search" />
                <span className="text-sm text-muted-foreground" data-testid="sync-all-count">{t('selectedCount', { count: selected.length })}</span>
            </div>
            <PlainTable
                testId="sync-all-pairs"
                headings={[
                    { key: 'select', label: <Checkbox checked={shown.length > 0 && shown.every(pair => pair.selected || !pair.usable)} onCheckedChange={(on) => { setMany(shown.map(pair => pair.source.Name), on === true); }} aria-label={t('selectAllDatabases')} data-testid="sync-all-select" /> },
                    { key: 'source', label: t('sourceDatabase') }, { key: 'size', label: t('size'), right: true }, { key: 'target', label: t('targetDatabase') }, { key: 'state', label: t('stateLabel') },
                ]}
            >
                {shown.map(({ source, target, create, usable, selected: on }) => (
                    <tr key={source.Name} data-testid="sync-all-pair" data-database={source.Name}>
                        <td className="w-10"><Checkbox checked={on} disabled={!usable} onCheckedChange={(value) => { setMany([source.Name], value === true); }} aria-label={t('selectDatabase', { name: source.Name })} /></td>
                        <td className={`break-all ${ph.mask}`}>{source.Name}</td>
                        <td className="whitespace-nowrap text-right tabular-nums">{source.Bytes != null && formatBytes(source.Bytes)}</td>
                        <td>
                            <SearchSelect
                                options={[
                                    ...(existing.has(source.Name) ? [] : [{ value: source.Name, label: t('newNamed', { name: source.Name }) }]),
                                    ...targets.databases.filter(database => database.CanAccess).map(database => ({ value: database.Name, label: database.Name })),
                                ]}
                                value={target}
                                onChange={(name) => { if (name) { setRenamed(new Map(renamed).set(source.Name, name)); setConfirmation(''); } }}
                                buttonClassName={`w-full md:w-72 ${ph.mask}`}
                                buttonProps={{ 'aria-label': t('targetOf', { name: source.Name }) }}
                            />
                        </td>
                        <td>{!usable ? <Badge variant="outline">{t('noAccess')}</Badge> : create ? <Badge variant="outline">{t('willBeCreated')}</Badge> : <Badge variant="secondary">{t('exists')}</Badge>}</td>
                    </tr>
                ))}
                {shown.length === 0 && <tr><td colSpan={5} className="text-muted-foreground">{t('noDatabases')}</td></tr>}
            </PlainTable>
            {onlyInTarget.length > 0 && <p className="text-sm text-muted-foreground" data-testid="sync-all-only-target">{t('onlyInTarget', { names: onlyInTarget.map(database => database.Name).join(', ') })}</p>}
            {twice && <p className="text-sm text-destructive">{t('sameTargetTwice')}</p>}
            <div className="flex flex-col gap-2">
                <Button className="self-start" variant="outline" disabled={busy || twice || selected.length === 0} onClick={() => { void start(false); }} data-testid="sync-all-compare">{t('compareAll', { count: selected.length })}</Button>
                <p className="text-xs text-muted-foreground">{t('compareAllHint')}</p>
            </div>
            <section className="flex flex-col gap-4 rounded-md border border-border p-4">
                <h2 className="text-sm font-semibold">{t('writeAllTitle')}</h2>
                <SyncOptions value={choices} onChange={setChoices} />
                {!choices.structure && selected.some(pair => pair.create) && <p className="text-sm text-muted-foreground">{t('missingSkipped')}</p>}
                {mustConfirm && <Confirmation label={selected.length === 1 ? t('confirmDeleteOne', { database: expected }) : t('confirmDeleteCount', { count: selected.length })} value={confirmation} onChange={setConfirmation} />}
                <Button
                    className="self-start" variant={mustConfirm ? 'destructive' : 'default'}
                    disabled={busy || twice || targetLocked || selected.length === 0 || !syncWrites(choices) || (mustConfirm && confirmation !== expected)}
                    onClick={() => { void start(true); }} data-testid="sync-all-write"
                >
                    {t('syncAllRun', { count: selected.length })}
                </Button>
            </section>
            <ErrorNote message={error} />
            {showRecent && <RecentTasks kinds={[SourceTaskKind.Sync]} />}
        </div>
    );
};
