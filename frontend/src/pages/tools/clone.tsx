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

import { Button, Input } from '@clidey/ux';
import { SourceTaskKind } from '@graphql';
import type { FC } from 'react';
import { useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage } from '@/pages/sync/sync-api';
import { Choice, Confirmation, ConnectionPicker, DatabasePicker, ErrorNote, Field, LockedNote, OptionRow } from './parts';
import { ToolPage } from './tool-page';
import { startTask, useDatabases, useOpenTask, useToolConnections } from './tools-api';

/** Copies a database on the same server or to another one. */
export const ClonePage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const openTask = useOpenTask();
    const [from, setFrom] = useState({ id: connections.current?.Id ?? '', database: connections.current?.Database ?? '' });
    const [targetId, setTargetId] = useState(connections.current?.Id ?? '');
    const [mode, setMode] = useState<'new' | 'existing'>('new');
    const [name, setName] = useState('');
    const [existing, setExisting] = useState('');
    const [schemaOnly, setSchemaOnly] = useState(false);
    const [keepOwners, setKeepOwners] = useState(false);
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const sources = useDatabases(from.id);
    const targets = useDatabases(targetId);
    const target = mode === 'new' ? name.trim() : existing;
    const locked = connections.isLocked(targetId);
    const same = from.id === targetId && from.database === target;
    const ready = Boolean(from.id && from.database && targetId && target) && !same && !locked && (mode === 'new' || confirmation === target);

    const run = async () => {
        setBusy(true);
        setError('');
        try {
            openTask(await startTask({
                Kind: SourceTaskKind.Clone, TargetConnectionId: targetId, SchemaOnly: schemaOnly, KeepOwners: keepOwners, Confirmation: confirmation,
                Items: [{ ConnectionId: from.id, Database: from.database, Target: target, Create: mode === 'new' }],
            }));
            setConfirmation('');
        } catch (failure) {
            setError(errorMessage(failure));
        } finally {
            setBusy(false);
        }
    };

    return (
        <ToolPage tool="clone" kinds={[SourceTaskKind.Clone]}>
            <div className="flex flex-wrap gap-4 rounded-md border border-border p-4">
                <ConnectionPicker connections={connections} value={from.id} onChange={(id) => { setFrom({ id, database: '' }); }} label={t('cloneFrom')} testId="clone-source" />
                <DatabasePicker databases={sources.databases} loading={sources.loading} value={from.database} onChange={(database) => { setFrom({ ...from, database }); }} label={t('database')} testId="clone-source-database" />
            </div>
            <div className="flex flex-col gap-4 rounded-md border border-border p-4">
                <ConnectionPicker connections={connections} value={targetId} onChange={(id) => { setTargetId(id); setExisting(''); setConfirmation(''); }} label={t('cloneTo')} testId="clone-target" />
                <LockedNote locked={locked} />
                <Choice
                    label={t('targetDatabase')} value={mode} onChange={setMode} testId="clone-mode"
                    options={[{ value: 'new', label: t('newDatabase'), hint: t('newDatabaseHint') }, { value: 'existing', label: t('existingDatabase'), hint: t('replaceHint') }]}
                />
                {mode === 'new'
                    ? <Field label={t('databaseName')}><Input className="md:w-96" value={name} onChange={(event) => { setName(event.target.value); }} aria-label={t('databaseName')} autoComplete="off" data-testid="clone-name" /></Field>
                    : <DatabasePicker databases={targets.databases} loading={targets.loading} value={existing} onChange={(value) => { setExisting(value); setConfirmation(''); }} label={t('databaseToReplace')} testId="clone-existing" />}
                <OptionRow checked={schemaOnly} onChange={setSchemaOnly} label={t('schemaOnlyOption')} />
                <OptionRow checked={keepOwners} onChange={setKeepOwners} label={t('keepOwners')} hint={t('keepOwnersHint')} />
            </div>
            {same && target && <p className="text-sm text-destructive">{t('sameDatabase')}</p>}
            {mode === 'existing' && existing && !same && <Confirmation label={t('confirmReplace', { database: existing })} value={confirmation} onChange={setConfirmation} />}
            <ErrorNote message={error || sources.error || targets.error} />
            <Button className="self-start" variant={mode === 'existing' ? 'destructive' : 'default'} disabled={!ready || busy} onClick={() => { void run(); }} data-testid="clone-run">{t('cloneRun')}</Button>
        </ToolPage>
    );
};
