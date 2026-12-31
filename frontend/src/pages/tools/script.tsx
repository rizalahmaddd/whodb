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

import { Alert, AlertDescription, Button, Label, TextArea } from '@clidey/ux';
import { SourceScriptMode, SourceTaskKind } from '@graphql';
import type { FC } from 'react';
import { useMemo, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage } from '@/pages/sync/sync-api';
import { Choice, Confirmation, ConnectionPicker, DatabaseList, ErrorNote, OptionRow } from './parts';
import { ToolPage } from './tool-page';
import { startTask, useDatabases, useOpenTask, useToolConnections } from './tools-api';

/** What another tool fills in when it opens this one. */
export type ScriptPreset = { connectionId: string; database: string; script: string };

const modes = [SourceScriptMode.DryRun, SourceScriptMode.Transaction, SourceScriptMode.Separate];

/** Runs the same SQL in several databases, on one server or on more. */
export const ScriptPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const preset = useLocation().state as ScriptPreset | null;
    const connections = useToolConnections();
    const openTask = useOpenTask();
    const [chosen, setChosen] = useState(preset?.connectionId ?? '');
    const connectionId = chosen || (connections.current?.Id ?? '');
    const { databases, loading, error: listError } = useDatabases(connectionId);
    const [selection, setSelection] = useState<ReadonlyMap<string, ReadonlySet<string>>>(() => new Map(preset ? [[preset.connectionId, new Set([preset.database])]] : []));
    const [script, setScript] = useState(preset?.script ?? '');
    const [mode, setMode] = useState(preset ? SourceScriptMode.Separate : SourceScriptMode.DryRun);
    const [stopOnError, setStopOnError] = useState(true);
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const items = useMemo(() => [...selection].flatMap(([id, names]) => [...names].map(name => ({ ConnectionId: id, Database: name }))), [selection]);
    const connectionCount = [...selection.values()].filter(names => names.size > 0).length;
    const elsewhere = [...selection].some(([id, names]) => id !== connectionId && names.size > 0);
    const writes = mode !== SourceScriptMode.DryRun;
    const locked = [...selection].some(([id, names]) => names.size > 0 && connections.isLocked(id));
    const mustConfirm = writes && items.length > 1;

    const run = async () => {
        setBusy(true);
        setError('');
        try {
            openTask(await startTask({ Kind: SourceTaskKind.Script, Script: script, Mode: mode, StopOnError: stopOnError, Confirmation: confirmation, Items: items }));
            setConfirmation('');
        } catch (failure) {
            setError(errorMessage(failure));
        } finally {
            setBusy(false);
        }
    };

    return (
        <ToolPage tool="script" kinds={[SourceTaskKind.Script]}>
            <ConnectionPicker connections={connections} value={connectionId} onChange={setChosen} label={t('connection')} />
            <DatabaseList databases={databases} loading={loading} selected={selection.get(connectionId) ?? new Set()} onChange={(names) => { setSelection(new Map(selection).set(connectionId, names)); setConfirmation(''); }} />
            {elsewhere && <p className="text-sm text-muted-foreground" data-testid="script-total">{t('scriptTotal', { count: items.length, connections: connectionCount })}</p>}
            <div className="flex flex-col gap-2">
                <Label htmlFor="tool-script">SQL</Label>
                <TextArea id="tool-script" className="min-h-40 font-mono text-sm" value={script} onChange={(event) => { setScript(event.target.value); }} spellCheck={false} data-testid="script-sql" />
            </div>
            <Choice label={t('howToRun')} value={mode} onChange={setMode} testId="script-mode" options={modes.map(value => ({ value, label: t(`mode.${value}`), hint: t(`modeHint.${value}`) }))} />
            <OptionRow checked={stopOnError} onChange={setStopOnError} label={t('stopOnError')} hint={t('stopOnErrorHint')} />
            {locked && <Alert variant="info" data-testid="tool-locked"><AlertDescription>{t('scriptLocked')}</AlertDescription></Alert>}
            {mustConfirm && <Confirmation label={t('confirmCount', { count: items.length })} value={confirmation} onChange={setConfirmation} />}
            <ErrorNote message={error || listError} />
            <Button className="self-start" variant={writes ? 'destructive' : 'default'} disabled={busy || !script.trim() || items.length === 0 || (writes && locked) || (mustConfirm && confirmation !== String(items.length))} onClick={() => { void run(); }} data-testid="script-run">{writes ? t('scriptRun', { count: items.length }) : t('scriptTest', { count: items.length })}</Button>
        </ToolPage>
    );
};
