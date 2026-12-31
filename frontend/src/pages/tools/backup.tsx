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

import { useMutation, useQuery } from '@apollo/client/react';
import { Badge, Button, ConfirmDialog, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, IconDownload, IconTrash, IconUpload, Input, Progress, toast } from '@clidey/ux';
import type { SourceBackupsQuery } from '@graphql';
import { DeleteSourceBackupDocument, SourceBackupsDocument, SourceTaskKind } from '@graphql';
import type { ChangeEvent, FC } from 'react';
import { useCallback, useRef, useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage, formatBytes } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import { Choice, Confirmation, ConnectionPicker, DatabaseList, DatabasePicker, ErrorNote, Field, LockedNote, OptionRow } from './parts';
import { ToolPage } from './tool-page';
import { backupUrl, startTask, useAfterTask, useDatabases, useOpenTask, useToolConnections } from './tools-api';
import { uploadBackup } from './upload';

type Backup = SourceBackupsQuery['SourceBackups'][number];

const RestoreDialog: FC<{ backup: Backup; onClose: () => void }> = ({ backup, onClose }) => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const openTask = useOpenTask();
    const [connectionId, setConnectionId] = useState(connections.current?.Id ?? '');
    const { databases, loading, error: listError } = useDatabases(connectionId);
    const [mode, setMode] = useState<'new' | 'existing'>('new');
    const [name, setName] = useState('');
    const [existing, setExisting] = useState('');
    const [keepOwners, setKeepOwners] = useState(false);
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);
    const target = mode === 'new' ? name.trim() : existing;
    const locked = connections.isLocked(connectionId);
    const ready = Boolean(connectionId && target) && !locked && (mode === 'new' || confirmation === target);

    const restore = async () => {
        setBusy(true);
        setError('');
        try {
            const id = await startTask({
                Kind: SourceTaskKind.Restore, BackupId: backup.Id, KeepOwners: keepOwners, Confirmation: confirmation,
                Items: [{ ConnectionId: connectionId, Database: backup.Database, Target: target, Create: mode === 'new' }],
            });
            onClose();
            openTask(id);
        } catch (failure) {
            setError(errorMessage(failure));
            setBusy(false);
        }
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-xl" data-testid="restore-dialog">
                <DialogHeader>
                    <DialogTitle>{t('restoreTitle', { database: backup.Database })}</DialogTitle>
                    <DialogDescription>{t('restoreDescription', { date: new Date(backup.CreatedAt).toLocaleString(), label: backup.Label })}</DialogDescription>
                </DialogHeader>
                <div className="flex min-w-0 flex-col gap-4">
                    <ConnectionPicker connections={connections} value={connectionId} onChange={(id) => { setConnectionId(id); setExisting(''); setConfirmation(''); }} label={t('restoreTo')} testId="restore-connection" />
                    <LockedNote locked={locked} />
                    <Choice
                        label={t('targetDatabase')} value={mode} onChange={setMode} testId="restore-mode"
                        options={[{ value: 'new', label: t('newDatabase'), hint: t('newDatabaseHint') }, { value: 'existing', label: t('existingDatabase'), hint: t('replaceHint') }]}
                    />
                    {mode === 'new'
                        ? <Field label={t('databaseName')}><Input value={name} onChange={(event) => { setName(event.target.value); }} aria-label={t('databaseName')} autoComplete="off" data-testid="restore-name" /></Field>
                        : <DatabasePicker databases={databases} loading={loading} value={existing} onChange={(value) => { setExisting(value); setConfirmation(''); }} label={t('databaseToReplace')} testId="restore-existing" />}
                    <OptionRow checked={keepOwners} onChange={setKeepOwners} label={t('keepOwners')} hint={t('keepOwnersHint')} />
                    {mode === 'existing' && existing && <Confirmation label={t('confirmReplace', { database: existing })} value={confirmation} onChange={setConfirmation} />}
                    <ErrorNote message={error || listError} />
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('cancel')}</Button>
                    <Button variant={mode === 'existing' ? 'destructive' : 'default'} disabled={!ready || busy} onClick={() => { void restore(); }} data-testid="restore-run">{t('restore')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};

const StoredBackups: FC<{ connectionId: string }> = ({ connectionId }) => {
    const { t } = useTranslation('pages/tools');
    const { data, error, refetch } = useQuery(SourceBackupsDocument, { fetchPolicy: 'network-only' });
    useAfterTask(useCallback(() => { void refetch(); }, [refetch]));
    const [remove] = useMutation(DeleteSourceBackupDocument);
    const [restoring, setRestoring] = useState<Backup>();
    const [deleting, setDeleting] = useState<Backup>();
    const [progress, setProgress] = useState<number>();
    const input = useRef<HTMLInputElement>(null);
    const uploading = useRef<AbortController>(null);
    const [search, setSearch] = useState('');
    const all = data?.SourceBackups ?? [];
    const text = search.trim().toLowerCase();
    const backups = all.filter(backup => [backup.Database, backup.Label].some(value => value.toLowerCase().includes(text)));

    const upload = async (event: ChangeEvent<HTMLInputElement>) => {
        const file = event.target.files?.[0];
        event.target.value = '';
        if (!file) return;
        const controller = new AbortController();
        uploading.current = controller;
        setProgress(0);
        try {
            await uploadBackup(connectionId, file, setProgress, controller.signal);
            await refetch();
        } catch (failure) {
            if (!controller.signal.aborted) toast.error(errorMessage(failure));
        } finally {
            setProgress(undefined);
        }
    };

    const handleDelete = async (backup: Backup) => {
        setDeleting(undefined);
        try {
            await remove({ variables: { id: backup.Id } });
            await refetch();
        } catch (failure) {
            toast.error(errorMessage(failure));
        }
    };

    return (
        <section className="flex flex-col gap-3">
            <div className="flex flex-wrap items-center gap-3">
                <h2 className="text-sm font-semibold">{t('storedBackups')}</h2>
                <input ref={input} type="file" className="hidden" onChange={(event) => { void upload(event); }} aria-label={t('uploadBackup')} data-testid="backup-file" />
                <Button className="ml-auto" size="sm" variant="outline" disabled={!connectionId || progress != null} onClick={() => { input.current?.click(); }}><IconUpload className="size-4" />{t('uploadBackup')}</Button>
            </div>
            <p className="text-xs text-muted-foreground">{t('storedHint')}</p>
            {progress != null && (
                <div className="flex items-center gap-3" role="status">
                    <Progress value={progress * 100} />
                    <Button size="sm" variant="outline" onClick={() => { uploading.current?.abort(); }}>{t('cancel')}</Button>
                </div>
            )}
            <ErrorNote message={error?.message ?? ''} />
            {data && all.length === 0 && <p className="text-sm text-muted-foreground">{t('noBackups')}</p>}
            {all.length > 0 && (
                <div className="flex flex-wrap items-center gap-3">
                    <Input className="w-full sm:w-72" value={search} onChange={(event) => { setSearch(event.target.value); }} placeholder={t('searchBackups')} aria-label={t('searchBackups')} data-testid="backup-search" />
                    <span className="text-xs text-muted-foreground" data-testid="backup-total">{t('backupTotal', { count: backups.length, size: formatBytes(backups.reduce((sum, backup) => sum + backup.Bytes, 0)) })}</span>
                </div>
            )}
            {backups.length > 0 && (
                <ul className="rounded-md border border-border">
                    {backups.map(backup => (
                        <li key={backup.Id} className="flex flex-wrap items-center gap-x-3 gap-y-2 border-b border-border px-3 py-2 text-sm last:border-b-0" data-testid="backup" data-database={backup.Database}>
                            <div className="min-w-0 flex-1 basis-60">
                                <p className={`break-all font-medium ${ph.mask}`}>{backup.Database}</p>
                                <p className="text-xs text-muted-foreground"><span className={ph.mask}>{backup.Label}</span> · {new Date(backup.CreatedAt).toLocaleString()} · {formatBytes(backup.Bytes)}</p>
                            </div>
                            {backup.Uploaded && <Badge variant="outline">{t('uploaded')}</Badge>}
                            {backup.Scheduled && <Badge variant="outline">{t('scheduled')}</Badge>}
                            {backup.SchemaOnly && <Badge variant="outline">{t('schemaOnly')}</Badge>}
                            {backup.Plain ? <Badge variant="outline">SQL</Badge> : <Button size="sm" variant="outline" onClick={() => { setRestoring(backup); }} data-testid="backup-restore">{t('restore')}</Button>}
                            <Button size="icon" variant="ghost" asChild aria-label={t('downloadOf', { name: backup.Database })}>
                                <a href={backupUrl(backup.Id)} download title={t('download')} data-testid="backup-download"><IconDownload className="size-4" /></a>
                            </Button>
                            <Button size="icon" variant="ghost" onClick={() => { setDeleting(backup); }} aria-label={t('deleteOf', { name: backup.Database })} title={t('delete')} data-testid="backup-delete"><IconTrash className="size-4" /></Button>
                        </li>
                    ))}
                </ul>
            )}
            {restoring && <RestoreDialog backup={restoring} onClose={() => { setRestoring(undefined); }} />}
            <ConfirmDialog
                open={deleting != null} onOpenChange={(open) => { if (!open) setDeleting(undefined); }}
                title={t('deleteBackupTitle')} description={t('deleteBackupDescription', { database: deleting?.Database ?? '' })}
                confirmLabel={t('delete')} cancelLabel={t('cancel')} confirmVariant="destructive" onConfirm={() => { if (deleting) void handleDelete(deleting); }}
            />
        </section>
    );
};

/** Makes backups of any number of databases and restores them to any server. */
export const BackupPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const openTask = useOpenTask();
    const [chosen, setChosen] = useState('');
    const connectionId = chosen || (connections.current?.Id ?? '');
    const { databases, loading, error: listError } = useDatabases(connectionId);
    const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
    const [format, setFormat] = useState<'restorable' | 'plain'>('restorable');
    const [schemaOnly, setSchemaOnly] = useState(false);
    const [error, setError] = useState('');
    const [busy, setBusy] = useState(false);

    const run = async () => {
        setBusy(true);
        setError('');
        try {
            openTask(await startTask({
                Kind: SourceTaskKind.Backup, SchemaOnly: schemaOnly, Plain: format === 'plain',
                Items: [...selected].map(name => ({ ConnectionId: connectionId, Database: name })),
            }));
        } catch (failure) {
            setError(errorMessage(failure));
        } finally {
            setBusy(false);
        }
    };

    return (
        <ToolPage tool="backup" kinds={[SourceTaskKind.Backup, SourceTaskKind.Restore]}>
            <ConnectionPicker connections={connections} value={connectionId} onChange={(id) => { setChosen(id); setSelected(new Set()); }} label={t('connection')} />
            <DatabaseList databases={databases} loading={loading} selected={selected} onChange={setSelected} />
            <Choice
                label={t('format')} value={format} onChange={setFormat} testId="backup-format"
                options={[{ value: 'restorable', label: t('formatRestorable'), hint: t('formatRestorableHint') }, { value: 'plain', label: t('formatPlain'), hint: t('formatPlainHint') }]}
            />
            <OptionRow checked={schemaOnly} onChange={setSchemaOnly} label={t('schemaOnlyOption')} testId="backup-schema-only" />
            <ErrorNote message={error || listError} />
            <Button className="self-start" disabled={selected.size === 0 || busy} onClick={() => { void run(); }} data-testid="backup-run">{t('backupRun', { count: selected.size })}</Button>
            <StoredBackups connectionId={connectionId} />
        </ToolPage>
    );
};
