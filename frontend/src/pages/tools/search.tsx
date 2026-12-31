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
import { Alert, AlertDescription, Button, Input } from '@clidey/ux';
import type { SourceNameSearchQuery } from '@graphql';
import { SourceNameSearchDocument, SourceTaskKind } from '@graphql';
import type { FC, FormEvent } from 'react';
import { useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import { Choice, ConnectionPicker, DatabaseList, ErrorNote, Field, OptionRow, PlainTable } from './parts';
import { ToolPage } from './tool-page';
import { startTask, useDatabases, useOpenTask, useToolConnections } from './tools-api';

/** Searches names or values in several databases at once. */
export const SearchPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const openTask = useOpenTask();
    const [chosen, setChosen] = useState('');
    const connectionId = chosen || (connections.current?.Id ?? '');
    const { databases, loading, error: listError } = useDatabases(connectionId);
    const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
    const [mode, setMode] = useState<'names' | 'values'>('names');
    const [term, setTerm] = useState('');
    const [exact, setExact] = useState(false);
    const [searchNames, searching] = useLazyQuery(SourceNameSearchDocument, { fetchPolicy: 'network-only' });
    const [result, setResult] = useState<SourceNameSearchQuery['SourceNameSearch']>();
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    const run = async (event: FormEvent) => {
        event.preventDefault();
        setError('');
        setResult(undefined);
        setBusy(true);
        try {
            if (mode === 'values') {
                openTask(await startTask({ Kind: SourceTaskKind.Search, Term: term, Exact: exact, Items: [...selected].map(name => ({ ConnectionId: connectionId, Database: name })) }));
                return;
            }
            const { data, error: failure } = await searchNames({ variables: { connectionId, databases: [...selected], term } });
            if (failure) throw failure;
            setResult(data?.SourceNameSearch);
        } catch (failure) {
            setError(errorMessage(failure));
        } finally {
            setBusy(false);
        }
    };

    return (
        <ToolPage tool="search" kinds={[SourceTaskKind.Search]}>
            <ConnectionPicker connections={connections} value={connectionId} onChange={(id) => { setChosen(id); setSelected(new Set()); setResult(undefined); }} label={t('connection')} />
            <DatabaseList databases={databases} loading={loading} selected={selected} onChange={setSelected} />
            <Choice label={t('searchFor')} value={mode} onChange={(value) => { setMode(value); setResult(undefined); }} testId="search-mode" options={[{ value: 'names', label: t('searchNames'), hint: t('searchNamesHint') }, { value: 'values', label: t('searchValues'), hint: t('searchValuesHint') }]} />
            <form className="flex flex-col gap-3" onSubmit={(event) => { void run(event); }}>
                <Field label={mode === 'names' ? t('nameTerm') : t('valueTerm')}><Input className="md:w-96" value={term} onChange={(event) => { setTerm(event.target.value); }} aria-label={mode === 'names' ? t('nameTerm') : t('valueTerm')} data-testid="search-term" /></Field>
                {mode === 'values' && <OptionRow checked={exact} onChange={setExact} label={t('exact')} hint={t('exactHint')} testId="search-exact" />}
                <Button className="self-start" type="submit" disabled={busy || searching.loading || selected.size === 0 || term.trim().length < 2} data-testid="search-run">{t('search')}</Button>
            </form>
            <ErrorNote message={error || listError} />
            {result && result.Errors.length > 0 && <Alert variant="destructive"><AlertDescription>{result.Errors.join('\n')}</AlertDescription></Alert>}
            {result && (result.Matches.length === 0 ? <p className="text-sm text-muted-foreground" data-testid="search-none">{t('searchNone')}</p> : (
                <PlainTable testId="search-names" headings={[{ key: 'database', label: t('database') }, { key: 'kind', label: t('kindLabel') }, { key: 'name', label: t('name') }, { key: 'type', label: t('type') }]}>
                    {result.Matches.map(match => (
                        <tr key={`${match.Database}.${match.Kind}.${match.Schema}.${match.Table}.${match.Name}.${match.Type}`} className={ph.mask}>
                            <td>{match.Database}</td><td>{t(`nameKind.${match.Kind}`)}</td><td className="break-all">{[match.Schema, match.Table, match.Name].filter(Boolean).join('.')}</td><td>{match.Type}</td>
                        </tr>
                    ))}
                </PlainTable>
            ))}
        </ToolPage>
    );
};
