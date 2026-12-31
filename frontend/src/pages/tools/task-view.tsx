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

/* oxlint-disable react/no-array-index-key -- steps, results, and cells have no identity and never reorder. */
import { useMutation } from '@apollo/client/react';
import { Alert, AlertDescription, Badge, Button, cn, IconArrowLeft, IconDownload, Progress } from '@clidey/ux';
import { DeleteSourceTaskDocument, RetrySourceTaskDocument, SourceTaskKind, SourceTaskStatus, SourceTaskStepState, StopSourceTaskDocument } from '@graphql';
import type { FC } from 'react';
import { useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage, formatBytes } from '@/pages/sync/sync-api';
import { Reconnecting, Working, WorkProgress } from '@/pages/sync/work-progress';
import { ph } from '@/utils/privacy';
import { ErrorNote } from './parts';
import type { ToolTask } from './tools-api';
import { backupUrl, formatDuration, fromTask, useToolTask } from './tools-api';

type Step = ToolTask['Steps'][number];
type BadgeVariant = 'default' | 'secondary' | 'destructive' | 'outline';

const statusVariants: Record<SourceTaskStatus, BadgeVariant> = {
    [SourceTaskStatus.Running]: 'default',
    [SourceTaskStatus.Stopped]: 'outline',
    [SourceTaskStatus.Failed]: 'destructive',
    [SourceTaskStatus.Done]: 'secondary',
};

const stateVariants: Record<SourceTaskStepState, BadgeVariant> = {
    [SourceTaskStepState.Pending]: 'outline',
    [SourceTaskStepState.Running]: 'default',
    [SourceTaskStepState.Done]: 'secondary',
    [SourceTaskStepState.Warning]: 'outline',
    [SourceTaskStepState.Skipped]: 'outline',
    [SourceTaskStepState.Failed]: 'destructive',
    [SourceTaskStepState.Stopped]: 'outline',
};

/** Badge naming the state of a task. */
export const TaskStatus: FC<{ status: SourceTaskStatus }> = ({ status }) => {
    const { t } = useTranslation('pages/tools');
    return <Badge variant={statusVariants[status]} data-testid="task-status" data-status={status}>{t(`status.${status}`)}</Badge>;
};

const ScriptResults: FC<{ results: Step['Results'] }> = ({ results }) => {
    const { t } = useTranslation('pages/tools');
    return results.map((result, index) => (
        <div key={index} className="flex min-w-0 flex-col gap-1">
            <p className="font-mono text-xs text-muted-foreground">{result.Command}</p>
            {result.Columns.length > 0 && (
                <div className={`max-h-72 overflow-auto rounded-md border border-border ${ph.mask}`}>
                    <table className="w-full border-separate border-spacing-0 text-left text-xs">
                        <thead><tr>{result.Columns.map((column, position) => <th key={position} scope="col" className="sticky top-0 border-b border-border bg-background px-2 py-1.5 font-medium">{column}</th>)}</tr></thead>
                        <tbody>
                            {result.Rows.map((row, rowIndex) => (
                                <tr key={rowIndex}>{row.map((value, position) => <td key={position} className={cn('max-w-80 truncate border-b border-border/50 px-2 py-1 font-mono', value == null && 'italic text-muted-foreground')} title={value ?? undefined}>{value ?? 'NULL'}</td>)}</tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
            {result.Truncated && <p className="text-xs text-muted-foreground">{t('firstRows', { count: result.Rows.length })}</p>}
        </div>
    ));
};

const SearchResults: FC<{ search: NonNullable<Step['Search']> }> = ({ search }) => {
    const { t } = useTranslation('pages/tools');
    return (
        <div className="flex min-w-0 flex-col gap-2">
            <p className="text-xs text-muted-foreground">{t('searchSummary', { tables: search.Tables, count: search.Matches.length })}</p>
            {search.Matches.map((match, index) => (
                <details key={index} className="rounded-md border border-border px-3 py-2" data-testid="search-match">
                    <summary className="cursor-pointer break-all font-mono text-xs">{match.Schema}.{match.Table}.{match.Column} ({match.Rows.length})</summary>
                    <ul className={`mt-2 flex max-h-60 flex-col gap-1 overflow-auto ${ph.mask}`}>{match.Rows.map((row, position) => <li key={position} className="break-all font-mono text-xs text-muted-foreground">{row}</li>)}</ul>
                </details>
            ))}
            {search.Skipped.length > 0 && <details className="text-xs text-muted-foreground"><summary className="cursor-pointer">{t('searchSkipped', { count: search.Skipped.length })}</summary><p className="mt-1 break-words">{search.Skipped.join(', ')}</p></details>}
        </div>
    );
};

const StepOutcome: FC<{ step: Step; kind: SourceTaskKind; follow: boolean }> = ({ step, kind, follow }) => {
    const { t } = useTranslation('pages/tools');
    const counts = step.Counts;
    const parts = counts ? [
        counts.Structure > 0 && t('countStructure', { count: counts.Structure }),
        counts.ToInsert > 0 && t('countToInsert', { count: counts.ToInsert }),
        counts.ToUpdate > 0 && t('countToUpdate', { count: counts.ToUpdate }),
        counts.Extra > 0 && t('countExtra', { count: counts.Extra }),
        counts.Inserted > 0 && t('countInserted', { count: counts.Inserted }),
        counts.Updated > 0 && t('countUpdated', { count: counts.Updated }),
        counts.Deleted > 0 && t('countDeleted', { count: counts.Deleted }),
    ].filter(Boolean) : [];
    return (
        <div className="flex min-w-0 flex-col gap-2 text-sm">
            {follow && step.State === SourceTaskStepState.Running && <WorkProgress progress={step.Progress} seconds={step.Seconds} bar={false} />}
            {step.Code && <p>{t(`code.${step.Code}`)}</p>}
            {parts.length > 0 && <p className="text-muted-foreground" data-testid="task-counts">{parts.join(', ')}</p>}
            {step.Error && <p className="whitespace-pre-wrap break-words text-destructive">{step.Error}</p>}
            {step.Notes.length > 0 && (
                <details className="text-xs text-muted-foreground">
                    <summary className="cursor-pointer">{t('notes', { count: step.Notes.length })}</summary>
                    <ul className="mt-1 list-disc pl-4">{step.Notes.map((note, index) => <li key={index} className="break-words">{note}</li>)}</ul>
                </details>
            )}
            {step.BackupId && (
                <a className="inline-flex items-center gap-2 underline underline-offset-4" href={backupUrl(step.BackupId)} download data-testid="task-download">
                    <IconDownload className="size-4" />{t('downloadSize', { size: formatBytes(step.Bytes) })}
                </a>
            )}
            {step.SyncJobId && <Link className="underline underline-offset-4" to={`/sync?job=${encodeURIComponent(step.SyncJobId)}`} state={fromTask} data-testid="task-sync-details">{t('syncDetails')}</Link>}
            {kind === SourceTaskKind.Script && <ScriptResults results={step.Results} />}
            {step.Search && <SearchResults search={step.Search} />}
        </div>
    );
};

const finished = new Set([SourceTaskStepState.Done, SourceTaskStepState.Warning, SourceTaskStepState.Skipped, SourceTaskStepState.Failed]);

/** Follows one task and shows what it did in each database. */
export const TaskView: FC<{ id: string; onClose: () => void }> = ({ id, onClose }) => {
    const { t } = useTranslation('pages/tools');
    const { task, error, offline, refetch } = useToolTask(id);
    const [stop, stopping] = useMutation(StopSourceTaskDocument, { variables: { id } });
    const [retry, retrying] = useMutation(RetrySourceTaskDocument, { variables: { id } });
    const [remove] = useMutation(DeleteSourceTaskDocument, { variables: { id } });
    const [actionError, setActionError] = useState('');
    const currentRow = useRef<HTMLLIElement>(null);

    const act = async (action: () => Promise<unknown>, after: () => void = refetch) => {
        setActionError('');
        try {
            await action();
            after();
        } catch (failure) {
            setActionError(errorMessage(failure));
        }
    };

    const back = <Button variant="ghost" size="sm" className="self-start" onClick={onClose} data-testid="task-back"><IconArrowLeft className="size-4" />{t('back')}</Button>;
    if (error) return <div className="flex flex-col gap-4">{back}<ErrorNote message={error} /></div>;
    if (!task) return <Loading />;

    const running = task.Status === SourceTaskStatus.Running;
    const done = task.Steps.filter(step => finished.has(step.State)).length;
    const current = task.Steps.find(step => step.State === SourceTaskStepState.Running);
    const failed = task.Steps.filter(step => step.State === SourceTaskStepState.Failed).length;
    return (
        <div className="flex flex-col gap-4" data-testid="task">
            {back}
            <div className="flex flex-wrap items-center gap-3">
                <TaskStatus status={task.Status} />
                <h1 className="text-base font-semibold">{t(`kind.${task.Kind}`)}</h1>
                <span className={`text-sm text-muted-foreground ${ph.mask}`}>{task.Target ? `${task.Source} → ${task.Target}` : task.Source}</span>
                <span className="text-xs text-muted-foreground">{new Date(task.CreatedAt).toLocaleString()}</span>
                <div className="ml-auto flex gap-2">
                    {running && <Button variant="outline" size="sm" disabled={stopping.loading} onClick={() => { void act(stop); }} data-testid="task-stop">{t('stop')}</Button>}
                    {(task.Status === SourceTaskStatus.Failed || task.Status === SourceTaskStatus.Stopped) && <Button size="sm" disabled={retrying.loading} onClick={() => { void act(retry); }} data-testid="task-retry">{t('retryRest')}</Button>}
                    {!running && <Button variant="outline" size="sm" onClick={() => { void act(remove, onClose); }}>{t('removeFromHistory')}</Button>}
                </div>
            </div>
            {task.Detail && <pre className={`max-h-40 overflow-auto rounded-md border border-border p-3 font-mono text-xs ${ph.mask}`}>{task.Detail}</pre>}
            {offline && <Reconnecting />}
            {running && (
                <div className="sticky top-0 z-10 flex flex-col gap-3 rounded-md border border-border bg-background p-4" data-testid="task-progress">
                    {task.Steps.length > 1 && (
                        <>
                            <p className="text-sm" role="status">{t('progress', { done, count: task.Steps.length })}</p>
                            <Progress value={100 * (done + (current?.Progress?.Share ?? 0)) / task.Steps.length} />
                        </>
                    )}
                    {current && (
                        <div className="flex min-w-0 flex-col gap-2">
                            <button type="button" className="inline-flex max-w-full cursor-pointer items-center gap-2 self-start text-left text-sm font-medium underline-offset-4 hover:underline" title={t('showInList')} onClick={() => { currentRow.current?.scrollIntoView({ block: 'center' }); }} data-testid="task-current">
                                <Working /><span className={`break-all ${ph.mask}`}>{current.Database}</span>
                            </button>
                            <WorkProgress progress={current.Progress} seconds={current.Seconds} />
                        </div>
                    )}
                </div>
            )}
            <ErrorNote message={task.Error} />
            <ErrorNote message={actionError} />
            {!running && failed > 0 && task.Steps.length > 1 && <Alert variant="destructive"><AlertDescription>{t('failedCount', { failed, count: task.Steps.length })}</AlertDescription></Alert>}
            <ul className="rounded-md border border-border" data-testid="task-steps">
                {task.Steps.map((step, index) => (
                    <li key={index} ref={step === current ? currentRow : undefined} aria-current={step === current || undefined} className={cn('grid gap-2 border-b border-border px-3 py-3 last:border-b-0 md:grid-cols-[minmax(0,18rem)_7rem_minmax(0,1fr)]', step === current && 'bg-primary/10')} data-testid="task-step" data-database={step.Database} data-state={step.State}>
                        <span className={`break-all text-sm font-medium ${ph.mask}`}>
                            {step.Database}{step.Target && step.Target !== step.Database && ` → ${step.Target}`}
                            {task.Kind === SourceTaskKind.Script && <span className="block text-xs font-normal text-muted-foreground">{step.Label}</span>}
                        </span>
                        <span className="flex flex-col items-start gap-1">
                            <Badge variant={stateVariants[step.State]}>{t(`state.${step.State}`)}</Badge>
                            {finished.has(step.State) && step.Seconds > 0 && <span className="text-xs tabular-nums text-muted-foreground">{formatDuration(step.Seconds)}</span>}
                        </span>
                        <StepOutcome step={step} kind={task.Kind} follow={task.Steps.length > 1} />
                    </li>
                ))}
            </ul>
        </div>
    );
};
