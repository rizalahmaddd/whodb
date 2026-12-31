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

import { useMutation } from '@apollo/client/react';
import { Alert, AlertDescription, Badge, Button, Checkbox, cn, IconArrowLeft, IconArrowRight, Input, Label, Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@clidey/ux';
import { DeleteSourceSyncDocument, ResumeSourceSyncDocument, SourceSyncStatus, SourceSyncTriggerPolicy, StopSourceSyncDocument, WriteSourceSyncDocument } from '@graphql';
import type { FC, ReactNode } from 'react';
import { useState } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import { ph } from '@/utils/privacy';
import { RowsDialog } from './rows-dialog';
import type { SyncJob } from './sync-api';
import { errorMessage, useSyncJob } from './sync-api';
import { Reconnecting, Working, WorkProgress } from './work-progress';

type JobTable = SyncJob['Tables'][number];

const differs = (table: JobTable) => !table.Blocked && table.ToInsert + table.ToUpdate + table.Extra > 0;

const statusVariants: Record<SourceSyncStatus, 'default' | 'secondary' | 'destructive' | 'outline'> = {
    [SourceSyncStatus.Running]: 'default',
    [SourceSyncStatus.Ready]: 'secondary',
    [SourceSyncStatus.Stopped]: 'outline',
    [SourceSyncStatus.Failed]: 'destructive',
    [SourceSyncStatus.Done]: 'secondary',
};

/** Badge naming the state of a job. */
export const JobStatus: FC<{ status: SourceSyncStatus }> = ({ status }) => {
    const { t } = useTranslation('pages/sync');
    return <Badge variant={statusVariants[status]} data-testid="sync-job-status" data-status={status}>{t(`status.${status}`)}</Badge>;
};

/** Names both databases of a job. */
export const JobSides: FC<{ job: SyncJob }> = ({ job }) => (
    <span className={`inline-flex min-w-0 flex-wrap items-center gap-2 text-sm ${ph.mask}`}>
        <span className="break-all">{job.Source.Label} / {job.Source.Database}</span>
        <IconArrowRight className="size-3 shrink-0" />
        <span className="break-all">{job.Target.Label} / {job.Target.Database}</span>
    </span>
);

const OptionRow: FC<{ checked: boolean; onChange: (on: boolean) => void; label: string; hint: string; testId: string }> = ({ checked, onChange, label, hint, testId }) => (
    <label className="flex items-start gap-3 text-sm">
        <Checkbox className="mt-0.5" checked={checked} onCheckedChange={(on) => { onChange(on === true); }} data-testid={testId} />
        <span className="flex flex-col"><span>{label}</span><span className="text-xs text-muted-foreground">{hint}</span></span>
    </label>
);

const WritePanel: FC<{ job: SyncJob; targetLocked: boolean; selected: ReadonlySet<string>; onWritten: () => void }> = ({ job, targetLocked, selected, onWritten }) => {
    const { t } = useTranslation('pages/sync');
    const [writeSync, { loading }] = useMutation(WriteSourceSyncDocument);
    const [insert, setInsert] = useState(true);
    const [update, setUpdate] = useState(false);
    const [remove, setRemove] = useState(false);
    const [backup, setBackup] = useState(true);
    const [triggers, setTriggers] = useState<SourceSyncTriggerPolicy>();
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');

    const tables = job.Tables.filter(table => differs(table) && selected.has(table.Id));
    const sum = (pick: (table: JobTable) => number) => tables.reduce((total, table) => total + pick(table), 0);
    const triggered = tables.filter(table => table.Triggers.length > 0);
    const ready = tables.length > 0 && (insert || update || remove) && (!remove || confirmation === job.Target.Database) && (triggered.length === 0 || triggers !== undefined);

    const write = async () => {
        setError('');
        try {
            await writeSync({
                variables: {
                    id: job.Id,
                    options: { Insert: insert, Update: update, Delete: remove, Backup: backup && (update || remove), Triggers: triggered.length > 0 ? triggers : undefined, Tables: tables.map(table => table.Id) },
                    confirmation: remove ? confirmation : undefined,
                },
            });
            onWritten();
        } catch (writeError) {
            setError(errorMessage(writeError));
        }
    };

    return (
        <section className="flex flex-col gap-4 rounded-md border border-border p-4" data-testid="sync-write">
            <h3 className="text-sm font-medium">{t('writeTitle', { database: job.Target.Database })}</h3>
            <div className="grid gap-3 md:grid-cols-2">
                <OptionRow checked={insert} onChange={setInsert} label={t('writeInsert', { count: sum(table => table.ToInsert) })} hint={t('writeInsertHint')} testId="sync-write-insert" />
                <OptionRow checked={update} onChange={setUpdate} label={t('writeUpdate', { count: sum(table => table.ToUpdate) })} hint={t('writeUpdateHint')} testId="sync-write-update" />
                <OptionRow checked={remove} onChange={setRemove} label={t('writeDelete', { count: sum(table => table.Extra) })} hint={t('writeDeleteHint')} testId="sync-write-delete" />
                {(update || remove) && <OptionRow checked={backup} onChange={setBackup} label={t('writeBackup')} hint={t('writeBackupHint')} testId="sync-write-backup" />}
            </div>
            {triggered.length > 0 && (
                <div className="flex flex-col gap-2">
                    <Label>{t('triggersLabel', { tables: triggered.map(table => `${table.Id} (${table.Triggers.join(', ')})`).join('; ') })}</Label>
                    <Select value={triggers ?? ''} onValueChange={(value) => { setTriggers(value as SourceSyncTriggerPolicy); }}>
                        <SelectTrigger className="w-full md:w-96" data-testid="sync-triggers"><SelectValue placeholder={t('chooseTriggers')} /></SelectTrigger>
                        <SelectContent>
                            {Object.values(SourceSyncTriggerPolicy).map(policy => <SelectItem key={policy} value={policy}>{t(`triggers.${policy}`)}</SelectItem>)}
                        </SelectContent>
                    </Select>
                    {triggers && <p className="text-xs text-muted-foreground">{t(`triggersHint.${triggers}`)}</p>}
                </div>
            )}
            {remove && (
                <div className="flex flex-col gap-2">
                    <Label htmlFor="sync-write-confirmation">{t('confirmDelete', { database: job.Target.Database })}</Label>
                    <Input id="sync-write-confirmation" className="md:w-96" value={confirmation} onChange={(event) => { setConfirmation(event.target.value); }} autoComplete="off" data-testid="sync-write-confirmation" />
                </div>
            )}
            {targetLocked && <Alert variant="warning"><AlertDescription>{t('targetLocked')}</AlertDescription></Alert>}
            {error && <Alert variant="destructive" data-testid="sync-error"><AlertDescription>{error}</AlertDescription></Alert>}
            <Button className="self-start" variant={remove ? 'destructive' : 'default'} disabled={!ready || loading || targetLocked} onClick={() => { void write(); }} data-testid="sync-write-run">
                {t('writeRun', { count: tables.length })}
            </Button>
        </section>
    );
};

/** Props for one job. */
export type JobViewProps = { id: string; isLocked: (connectionId: string) => boolean; onClose: () => void };

/** Follows one job and writes its differences. */
export const JobView: FC<JobViewProps> = ({ id, isLocked, onClose }) => {
    const { t } = useTranslation('pages/sync');
    const { job, error, offline, refetch } = useSyncJob(id);
    const [stop, stopping] = useMutation(StopSourceSyncDocument, { variables: { id } });
    const [resume, resuming] = useMutation(ResumeSourceSyncDocument, { variables: { id } });
    const [remove] = useMutation(DeleteSourceSyncDocument, { variables: { id } });
    const [actionError, setActionError] = useState('');
    const [excluded, setExcluded] = useState<ReadonlySet<string>>(new Set());
    const [rowsOf, setRowsOf] = useState<JobTable>();

    const act = async (action: () => Promise<unknown>, after: () => void = refetch) => {
        setActionError('');
        try {
            await action();
            after();
        } catch (failure) {
            setActionError(errorMessage(failure));
        }
    };

    const back = <Button variant="ghost" size="sm" className="self-start" onClick={onClose} data-testid="sync-back"><IconArrowLeft className="size-4" />{t('backToSetup')}</Button>;
    if (error) return <div className="flex flex-col gap-4">{back}<Alert variant="destructive" data-testid="sync-error"><AlertDescription>{error}</AlertDescription></Alert></div>;
    if (!job) return <Loading />;

    const running = job.Status === SourceSyncStatus.Running;
    const ready = job.Status === SourceSyncStatus.Ready;
    const resumable = job.Status === SourceSyncStatus.Stopped || job.Status === SourceSyncStatus.Failed;
    const targetLocked = isLocked(job.Target.ConnectionId);
    const different = job.Tables.filter(differs);
    const selected = new Set(different.filter(table => !excluded.has(table.Id)).map(table => table.Id));

    const outcome = (table: JobTable): ReactNode => {
        const parts = [
            table.Inserted > 0 && t('inserted', { count: table.Inserted }),
            table.Updated > 0 && t('updated', { count: table.Updated }),
            table.Deleted > 0 && t('deleted', { count: table.Deleted }),
            table.Skipped > 0 && t('skipped', { count: table.Skipped }),
        ].filter(Boolean);
        return parts.length > 0 ? parts.join(', ') : '–';
    };

    return (
        <div className="flex flex-col gap-4" data-testid="sync-job">
            {back}
            <div className="flex flex-wrap items-center gap-3">
                <JobStatus status={job.Status} />
                <JobSides job={job} />
                <div className="ml-auto flex gap-2">
                    {running && <Button variant="outline" size="sm" disabled={stopping.loading} onClick={() => { void act(stop); }} data-testid="sync-stop">{t('stop')}</Button>}
                    {resumable && <Button size="sm" disabled={resuming.loading || (targetLocked && job.Writing)} onClick={() => { void act(resume); }} data-testid="sync-resume">{t('resume')}</Button>}
                    {!running && <Button variant="outline" size="sm" onClick={() => { void act(remove, onClose); }}>{t('deleteJob')}</Button>}
                </div>
            </div>
            {offline && <Reconnecting />}
            {running && (
                <div className="sticky top-0 z-10 rounded-md border border-border bg-background p-4">
                    <WorkProgress progress={job.Progress} seconds={job.Seconds} />
                </div>
            )}
            {job.Error && <Alert variant="destructive" data-testid="sync-error"><AlertDescription>{job.Error}</AlertDescription></Alert>}
            {actionError && <Alert variant="destructive"><AlertDescription>{actionError}</AlertDescription></Alert>}
            {!running && job.Statements > 0 && <p className="text-sm" data-testid="sync-statements">{t('statementProgress', { done: job.StatementsDone, count: job.Statements })}</p>}
            {ready && different.length === 0 && <Alert variant="success" data-testid="sync-data-same"><AlertDescription>{t('dataSame')}</AlertDescription></Alert>}
            {job.Tables.length > 0 && (
                <div className="overflow-x-auto rounded-md border border-border" data-testid="sync-job-tables">
                    <table className="w-full min-w-[48rem] text-left text-sm">
                        <thead className="text-xs text-muted-foreground">
                            <tr className="border-b border-border">
                                {ready && <th scope="col" className="w-10 px-3 py-2"><span className="sr-only">{t('select')}</span></th>}
                                <th scope="col" className="px-3 py-2 font-medium">{t('table')}</th>
                                <th scope="col" className="px-3 py-2 text-right font-medium">{t('compared')}</th>
                                <th scope="col" className="px-3 py-2 text-right font-medium">{t('toInsert')}</th>
                                <th scope="col" className="px-3 py-2 text-right font-medium">{t('toUpdate')}</th>
                                <th scope="col" className="px-3 py-2 text-right font-medium">{t('extra')}</th>
                                <th scope="col" className="px-3 py-2 font-medium">{t('written')}</th>
                                <th scope="col" className="px-3 py-2"><span className="sr-only">{t('viewRows')}</span></th>
                            </tr>
                        </thead>
                        <tbody>
                            {job.Tables.map(table => (
                                <tr key={table.Ordinal} className={cn('border-b border-border align-top last:border-b-0', job.Progress?.Table === table.Id && 'bg-primary/10')} data-testid="sync-job-table" data-table={table.Id} aria-current={job.Progress?.Table === table.Id || undefined}>
                                    {ready && (
                                        <td className="px-3 py-2">
                                            <Checkbox
                                                checked={selected.has(table.Id)}
                                                disabled={!differs(table)}
                                                onCheckedChange={(on) => {
                                                    setExcluded(current => {
                                                        const next = new Set(current);
                                                        if (on === true) next.delete(table.Id);
                                                        else next.add(table.Id);
                                                        return next;
                                                    });
                                                }}
                                                aria-label={t('selectObject', { name: table.Id })}
                                            />
                                        </td>
                                    )}
                                    <td className="px-3 py-2">
                                        <div className="flex flex-wrap items-center gap-2">
                                            {job.Progress?.Table === table.Id && <Working />}
                                            <span className="break-all">{table.Id}</span>
                                            {table.Blocked && <Badge variant="outline">{t('notCompared')}</Badge>}
                                        </div>
                                        {table.Error && <p className="mt-1 text-xs text-destructive">{table.Error}</p>}
                                        {table.Notes.map(note => <p key={note.Code} className="mt-1 text-xs text-muted-foreground" data-note={note.Code}>{t(`note.${note.Code}`, { items: note.Items.join(', ') })}</p>)}
                                        {table.Backup && <p className="mt-1 break-all text-xs text-muted-foreground">{t('backupIn', { table: table.Backup })}</p>}
                                    </td>
                                    <td className="px-3 py-2 text-right tabular-nums">{table.Compared.toLocaleString()}</td>
                                    <td className="px-3 py-2 text-right tabular-nums">{table.ToInsert.toLocaleString()}</td>
                                    <td className="px-3 py-2 text-right tabular-nums">{table.ToUpdate.toLocaleString()}</td>
                                    <td className="px-3 py-2 text-right tabular-nums">{table.Extra.toLocaleString()}</td>
                                    <td className="px-3 py-2">{outcome(table)}</td>
                                    <td className="px-3 py-2 text-right">
                                        {ready && table.Keyed && differs(table) && <Button variant="ghost" size="sm" onClick={() => { setRowsOf(table); }} data-testid="sync-view-rows">{t('viewRows')}</Button>}
                                    </td>
                                </tr>
                            ))}
                        </tbody>
                    </table>
                </div>
            )}
            {ready && different.length > 0 && <WritePanel key={job.Id} job={job} targetLocked={targetLocked} selected={selected} onWritten={refetch} />}
            {rowsOf && <RowsDialog jobId={job.Id} ordinal={rowsOf.Ordinal} table={rowsOf.Id} onClose={() => { setRowsOf(undefined); }} />}
        </div>
    );
};
