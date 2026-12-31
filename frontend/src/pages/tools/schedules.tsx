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
import { Alert, AlertDescription, Badge, Button, ConfirmDialog, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, Select, SelectContent, SelectItem, SelectTrigger, SelectValue, Switch, toast } from '@clidey/ux';
import type { SourceSchedulesQuery } from '@graphql';
import { DeleteSourceScheduleDocument, RunSourceScheduleDocument, SaveSourceScheduleDocument, SetSourceScheduleEnabledDocument, SourceSchedulesDocument, SourceScheduleUnit, SourceTaskKind, SourceTaskStatus } from '@graphql';
import type { FC } from 'react';
import { useCallback, useMemo, useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import { Choice, Confirmation, ConnectionPicker, DatabaseList, ErrorNote, Field, LockedNote } from './parts';
import type { SyncChoices } from './sync-options';
import { safeChoices, syncInput, SyncOptions, syncWrites } from './sync-options';
import { TaskStatus } from './task-view';
import { ToolPage } from './tool-page';
import { useAfterTask, useDatabases, useOpenTask, useToolConnections } from './tools-api';

type Schedule = SourceSchedulesQuery['SourceSchedules'][number];

const weekdays = [1, 2, 3, 4, 5, 6, 0];
const maxKept = 365;
const localZone = Intl.DateTimeFormat().resolvedOptions().timeZone;
/** What the server expects as confirmation for a task on every database. */
const everyDatabase = 'all';

function useWeekdayNames(): string[] {
    return useMemo(() => {
        const format = new Intl.DateTimeFormat(undefined, { weekday: 'long', timeZone: 'UTC' });
        // 7 January 2024 was a Sunday.
        return [0, 1, 2, 3, 4, 5, 6].map(day => format.format(new Date(Date.UTC(2024, 0, 7 + day))));
    }, []);
}

/** A schedule holds 0 or nothing in the fields its kind does not use. */
const stored = (value: string | number | undefined, otherwise: string): string => value ? String(value) : otherwise;

/** Reads the choices of a stored sync back into the form. */
function choicesOf({ Structure: structure, Data: data }: Schedule): SyncChoices {
    if (!data) return { ...safeChoices, structure, insert: false };
    const { Insert: insert, Update: update, Delete: remove, Backup: backup, Triggers: triggers } = data;
    // Without overwriting or deleting, the form does not offer a backup.
    return { structure, insert, update, remove, backup: update || remove ? backup : safeChoices.backup, triggers };
}

const ScheduleDialog: FC<{ editing?: Schedule; onClose: () => void; onSaved: () => void }> = ({ editing, onClose, onSaved }) => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const dayNames = useWeekdayNames();
    const [name, setName] = useState(editing?.Name ?? '');
    const [kind, setKind] = useState<SourceTaskKind.Backup | SourceTaskKind.Sync>(editing?.Kind === SourceTaskKind.Sync ? SourceTaskKind.Sync : SourceTaskKind.Backup);
    const [connectionId, setConnectionId] = useState(editing?.ConnectionId ?? connections.current?.Id ?? '');
    const [targetId, setTargetId] = useState(editing?.TargetConnectionId ?? '');
    const [scope, setScope] = useState<'all' | 'some'>(editing && editing.Databases.length > 0 ? 'some' : 'all');
    const [selected, setSelected] = useState<ReadonlySet<string>>(new Set(editing?.Databases));
    const [keepLast, setKeepLast] = useState(stored(editing?.KeepLast, '7'));
    const [choices, setChoices] = useState<SyncChoices>(editing?.Kind === SourceTaskKind.Sync ? choicesOf(editing) : safeChoices);
    const [unit, setUnit] = useState(editing?.Unit ?? SourceScheduleUnit.Day);
    const [every, setEvery] = useState(stored(editing?.Every, '6'));
    const [clock, setClock] = useState(stored(editing?.Clock, '02:00'));
    const [weekday, setWeekday] = useState(String(editing?.Weekday ?? 0));
    const zone = stored(editing?.Zone, localZone);
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');
    const { databases, loading, error: listError } = useDatabases(connectionId);
    const targets = useDatabases(kind === SourceTaskKind.Sync ? targetId : '');
    const [save, saving] = useMutation(SaveSourceScheduleDocument);

    const sync = kind === SourceTaskKind.Sync;
    const names = [...selected];
    const locked = sync && connections.isLocked(targetId);
    const same = sync && connectionId === targetId;
    const expected = scope === 'all' ? everyDatabase : names.length === 1 ? names[0] : String(names.length);
    const mustConfirm = sync && choices.remove;
    const keep = Number(keepLast);
    const ready = Boolean(name.trim() && connectionId) && (scope === 'all' || names.length > 0) && !locked && !same
        && (sync ? Boolean(targetId) && !targets.loading && syncWrites(choices) : Number.isInteger(keep) && keep >= 1 && keep <= maxKept) && (!mustConfirm || confirmation === expected);

    const handleSave = async () => {
        setError('');
        const existing = new Set(targets.databases.map(database => database.Name));
        try {
            await save({
                variables: {
                    schedule: {
                        Id: editing?.Id, Name: name.trim(), Unit: unit, Every: Number(every), Clock: clock, Weekday: Number(weekday), Zone: zone, KeepLast: sync ? undefined : keep,
                        Task: {
                            Kind: kind, ConnectionId: connectionId, TargetConnectionId: sync ? targetId : undefined, All: scope === 'all', Confirmation: mustConfirm ? confirmation : undefined,
                            Items: scope === 'all' ? [] : names.map(database => ({ ConnectionId: connectionId, Database: database, ...(sync ? { Target: database, Create: !existing.has(database) } : {}) })),
                            ...(sync ? syncInput(choices) : {}),
                        },
                    },
                },
            });
            onSaved();
            onClose();
        } catch (failure) {
            setError(errorMessage(failure));
        }
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl" data-testid="schedule-dialog">
                <DialogHeader><DialogTitle>{editing ? t('editSchedule') : t('newSchedule')}</DialogTitle><DialogDescription>{t('newScheduleHint')}</DialogDescription></DialogHeader>
                <div className="flex min-w-0 flex-col gap-4">
                    <Field label={t('name')}><Input value={name} maxLength={100} onChange={(event) => { setName(event.target.value); }} aria-label={t('name')} data-testid="schedule-name" /></Field>
                    <Choice label={t('whatToDo')} value={kind} onChange={(value) => { setKind(value); setConfirmation(''); }} testId="schedule-kind" options={[{ value: SourceTaskKind.Backup as const, label: t('kind.BACKUP') }, { value: SourceTaskKind.Sync as const, label: t('kind.SYNC') }]} />
                    <ConnectionPicker connections={connections} value={connectionId} onChange={(id) => { setConnectionId(id); setSelected(new Set()); }} label={sync ? t('cloneFrom') : t('connection')} testId="schedule-connection" />
                    {sync && <ConnectionPicker connections={connections} value={targetId} onChange={setTargetId} label={t('cloneTo')} testId="schedule-target" />}
                    {same && <p className="text-sm text-destructive">{t('sameConnection')}</p>}
                    <LockedNote locked={locked} />
                    <Choice label={t('databases')} value={scope} onChange={(value) => { setScope(value); setConfirmation(''); }} testId="schedule-scope" options={[{ value: 'all', label: t('everyDatabase'), hint: t('everyDatabaseHint') }, { value: 'some', label: t('someDatabases') }]} />
                    {scope === 'some' && <DatabaseList databases={databases} loading={loading} selected={selected} onChange={(value) => { setSelected(value); setConfirmation(''); }} />}
                    {sync ? <SyncOptions value={choices} onChange={setChoices} /> : <Field label={t('keepLast')}><Input className="w-32" type="number" min={1} max={maxKept} value={keepLast} onChange={(event) => { setKeepLast(event.target.value); }} aria-label={t('keepLast')} data-testid="schedule-keep" /></Field>}
                    <div className="flex flex-wrap items-end gap-4">
                        <Field label={t('repeat')}>
                            <Select value={unit} onValueChange={(value) => { setUnit(value as SourceScheduleUnit); }}>
                                <SelectTrigger className="w-44" aria-label={t('repeat')} data-testid="schedule-unit"><SelectValue /></SelectTrigger>
                                <SelectContent>{Object.values(SourceScheduleUnit).map(value => <SelectItem key={value} value={value}>{t(`unit.${value}`)}</SelectItem>)}</SelectContent>
                            </Select>
                        </Field>
                        {unit === SourceScheduleUnit.Hours && <Field label={t('hoursBetween')}><Input className="w-28" type="number" min={1} max={168} value={every} onChange={(event) => { setEvery(event.target.value); }} aria-label={t('hoursBetween')} data-testid="schedule-every" /></Field>}
                        {unit === SourceScheduleUnit.Week && (
                            <Field label={t('day')}>
                                <Select value={weekday} onValueChange={setWeekday}>
                                    <SelectTrigger className="w-40" aria-label={t('day')}><SelectValue /></SelectTrigger>
                                    <SelectContent>{weekdays.map(day => <SelectItem key={day} value={String(day)}>{dayNames[day]}</SelectItem>)}</SelectContent>
                                </Select>
                            </Field>
                        )}
                        {unit !== SourceScheduleUnit.Hours && <Field label={t('timeIn', { zone })}><Input className="dark:[color-scheme:dark] w-32" type="time" value={clock} onChange={(event) => { setClock(event.target.value); }} aria-label={t('timeIn', { zone })} data-testid="schedule-clock" /></Field>}
                    </div>
                    {mustConfirm && <Confirmation label={t('confirmScheduleDelete', { text: expected })} value={confirmation} onChange={setConfirmation} />}
                    <Alert variant="info"><AlertDescription>{t('scheduleCredentials')}</AlertDescription></Alert>
                    <ErrorNote message={error || listError || targets.error} />
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={onClose}>{t('cancel')}</Button>
                    <Button disabled={!ready || saving.loading} onClick={() => { void handleSave(); }} data-testid="schedule-save">{t('saveSchedule')}</Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};

/** Runs backups and syncs at fixed times. */
export const SchedulesPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const openTask = useOpenTask();
    const dayNames = useWeekdayNames();
    const { data, error, refetch } = useQuery(SourceSchedulesDocument, { fetchPolicy: 'network-only' });
    useAfterTask(useCallback(() => { void refetch(); }, [refetch]));
    const [setEnabled] = useMutation(SetSourceScheduleEnabledDocument);
    const [runNow, running] = useMutation(RunSourceScheduleDocument);
    const [remove] = useMutation(DeleteSourceScheduleDocument);
    const [creating, setCreating] = useState(false);
    const [editing, setEditing] = useState<Schedule>();
    const [deleting, setDeleting] = useState<Schedule>();
    const schedules = data?.SourceSchedules ?? [];

    const act = async (action: () => Promise<unknown>) => {
        try {
            await action();
            await refetch();
        } catch (failure) {
            toast.error(errorMessage(failure));
        }
    };
    const cadence = (schedule: Schedule) => {
        switch (schedule.Unit) {
            case SourceScheduleUnit.Hours: return t('everyHours', { count: schedule.Every });
            case SourceScheduleUnit.Day: return t('everyDay', { clock: schedule.Clock, zone: schedule.Zone });
            case SourceScheduleUnit.Week: return t('everyWeek', { day: dayNames[schedule.Weekday], clock: schedule.Clock, zone: schedule.Zone });
        }
    };
    const run = async (id: string) => {
        const { data: started } = await runNow({ variables: { id } });
        if (started) openTask(started.RunSourceSchedule.Id);
    };

    return (
        <ToolPage tool="schedules" kinds={[SourceTaskKind.Backup, SourceTaskKind.Sync]} actions={<Button size="sm" onClick={() => { setCreating(true); }} data-testid="schedule-new">{t('newSchedule')}</Button>}>
            <ErrorNote message={error?.message ?? ''} />
            {data && schedules.length === 0 && <p className="text-sm text-muted-foreground" data-testid="schedules-none">{t('noSchedules')}</p>}
            {schedules.length > 0 && (
                <ul className="rounded-md border border-border">
                    {schedules.map(schedule => (
                        <li key={schedule.Id} className="flex flex-wrap items-center gap-x-4 gap-y-2 border-b border-border px-3 py-3 text-sm last:border-b-0" data-testid="schedule" data-name={schedule.Name}>
                            <Switch checked={schedule.Enabled} onCheckedChange={(enabled) => { void act(() => setEnabled({ variables: { id: schedule.Id, enabled } })); }} aria-label={t('enabledOf', { name: schedule.Name })} data-testid="schedule-enabled" />
                            <div className="flex min-w-0 flex-1 basis-72 flex-col gap-1">
                                <p className="flex flex-wrap items-center gap-2 font-medium">{schedule.Name}<Badge variant="outline">{t(`kind.${schedule.Kind}`)}</Badge>{schedule.LastStatus && schedule.LastStatus !== SourceTaskStatus.Done && <TaskStatus status={schedule.LastStatus} />}</p>
                                <p className={`text-xs text-muted-foreground ${ph.mask}`}>{schedule.Target ? `${schedule.Source} → ${schedule.Target}` : schedule.Source} · {schedule.Databases.length > 0 ? schedule.Databases.join(', ') : t('everyDatabase')}</p>
                                <p className="text-xs text-muted-foreground">{cadence(schedule)}{schedule.Enabled && ` · ${t('nextRun', { date: new Date(schedule.NextRun).toLocaleString() })}`}{schedule.LastRun && ` · ${t('lastRun', { date: new Date(schedule.LastRun).toLocaleString() })}`}</p>
                                {schedule.LastError && <p className="text-xs text-destructive">{schedule.LastError}</p>}
                            </div>
                            {schedule.LastTaskId && <Button size="sm" variant="outline" onClick={() => { openTask(schedule.LastTaskId); }}>{t('lastResult')}</Button>}
                            <Button size="sm" variant="outline" disabled={running.loading} onClick={() => { void act(() => run(schedule.Id)); }} data-testid="schedule-run">{t('runNow')}</Button>
                            <Button size="sm" variant="outline" onClick={() => { setEditing(schedule); }} data-testid="schedule-edit">{t('edit')}</Button>
                            <Button size="sm" variant="outline" onClick={() => { setDeleting(schedule); }} data-testid="schedule-delete">{t('delete')}</Button>
                        </li>
                    ))}
                </ul>
            )}
            {(creating || editing) && <ScheduleDialog editing={editing} onClose={() => { setCreating(false); setEditing(undefined); }} onSaved={() => { void refetch(); }} />}
            <ConfirmDialog
                open={deleting != null} onOpenChange={(open) => { if (!open) setDeleting(undefined); }}
                title={t('deleteScheduleTitle', { name: deleting?.Name ?? '' })} description={t('deleteScheduleDescription')} confirmLabel={t('delete')} cancelLabel={t('cancel')} confirmVariant="destructive"
                onConfirm={() => { const id = deleting?.Id; setDeleting(undefined); if (id) void act(() => remove({ variables: { id } })); }}
            />
        </ToolPage>
    );
};
