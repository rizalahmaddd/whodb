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

/* oxlint-disable react/no-array-index-key -- result rows and cells have no identity and never reorder. */
import { useLazyQuery } from '@apollo/client/react';
import { Alert, AlertDescription, Button, cn, Label, TextArea } from '@clidey/ux';
import type { SourceSyncQueryQuery } from '@graphql';
import { SourceSyncQueryDocument } from '@graphql';
import type { FC } from 'react';
import { useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import type { SyncSides } from './sync-api';
import { errorMessage } from './sync-api';

type ResultSet = SourceSyncQueryQuery['SourceSyncQuery']['Source'];

const ResultTable: FC<{ label: string; result: ResultSet; testId: string }> = ({ label, result, testId }) => {
    const { t } = useTranslation('pages/sync');
    const unmatched = new Set(result.Unmatched);
    return (
        <section className="flex min-w-0 flex-col gap-2" data-testid={testId}>
            <h3 className="text-sm font-medium">{label}</h3>
            <p className="text-xs text-muted-foreground">
                {result.Truncated ? t('resultTruncated', { count: result.Rows.length }) : t('resultCount', { count: result.Rows.length })}
                {' · '}
                {t('resultUnmatched', { count: unmatched.size })}
            </p>
            <div className="max-h-[50vh] overflow-auto rounded-md border border-border">
                <table className="w-full border-separate border-spacing-0 text-left text-xs">
                    <thead>
                        <tr>{result.Columns.map((column, index) => <th key={`${index}-${column}`} scope="col" className="sticky top-0 border-b border-border bg-background px-2 py-1.5 font-medium">{column}</th>)}</tr>
                    </thead>
                    <tbody>
                        {result.Rows.map((row, rowIndex) => (
                            <tr key={rowIndex} className={cn(unmatched.has(rowIndex) && 'bg-amber-500/15')} data-unmatched={unmatched.has(rowIndex)}>
                                {row.map((value, index) => <td key={index} className={cn('max-w-80 truncate border-b border-border/50 px-2 py-1 font-mono', value == null && 'italic text-muted-foreground')} title={value ?? undefined}>{value ?? 'NULL'}</td>)}
                            </tr>
                        ))}
                    </tbody>
                </table>
            </div>
        </section>
    );
};

/** Runs one read-only query on both databases and marks the rows that differ. */
export const QueryTab: FC<{ sides: SyncSides }> = ({ sides }) => {
    const { t } = useTranslation('pages/sync');
    const [runQuery, { loading }] = useLazyQuery(SourceSyncQueryDocument, { fetchPolicy: 'network-only' });
    const [query, setQuery] = useState('');
    const [result, setResult] = useState<SourceSyncQueryQuery['SourceSyncQuery']>();
    const [error, setError] = useState('');

    const run = async () => {
        if (!query.trim() || loading) return;
        setError('');
        try {
            const { data, error: queryError } = await runQuery({ variables: { ...sides, query } });
            if (queryError) throw queryError;
            setResult(data?.SourceSyncQuery);
        } catch (runError) {
            setResult(undefined);
            setError(errorMessage(runError));
        }
    };

    return (
        <div className="flex flex-col gap-4">
            <div className="flex flex-col gap-2">
                <Label htmlFor="sync-query">{t('queryLabel')}</Label>
                <TextArea
                    id="sync-query"
                    className="min-h-28 font-mono text-sm"
                    value={query}
                    onChange={(event) => { setQuery(event.target.value); }}
                    onKeyDown={(event) => { if (event.key === 'Enter' && (event.metaKey || event.ctrlKey)) { event.preventDefault(); void run(); } }}
                    placeholder="SELECT status, count(*) FROM orders GROUP BY status"
                    spellCheck={false}
                    data-testid="sync-query"
                />
                <div className="flex items-center gap-3">
                    <Button disabled={loading || !query.trim()} onClick={() => { void run(); }} data-testid="sync-query-run">{t('runOnBoth')}</Button>
                    <p className="text-xs text-muted-foreground">{t('queryHint')}</p>
                </div>
            </div>
            {error && <Alert variant="destructive" data-testid="sync-error"><AlertDescription>{error}</AlertDescription></Alert>}
            {result && (
                <div className="grid gap-4 lg:grid-cols-2">
                    <ResultTable label={t('source')} result={result.Source} testId="sync-query-source" />
                    <ResultTable label={t('target')} result={result.Target} testId="sync-query-target" />
                </div>
            )}
        </div>
    );
};
