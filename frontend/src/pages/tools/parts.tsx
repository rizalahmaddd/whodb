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

import { Alert, AlertDescription, Checkbox, cn, IconLock, Input, Label, SearchSelect } from '@clidey/ux';
import type { FC, ReactNode } from 'react';
import { useId, useMemo, useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { formatBytes } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import type { ServerDatabase, ToolConnections } from './tools-api';

/** Shows a failure, or nothing. */
export const ErrorNote: FC<{ message: string }> = ({ message }) => message
    ? <Alert variant="destructive" data-testid="tool-error"><AlertDescription className="whitespace-pre-wrap break-words">{message}</AlertDescription></Alert>
    : null;

/** Says that the connection is locked, when it is. */
export const LockedNote: FC<{ locked: boolean }> = ({ locked }) => {
    const { t } = useTranslation('pages/tools');
    return locked ? <Alert variant="info" data-testid="tool-locked"><AlertDescription>{t('connectionLocked')}</AlertDescription></Alert> : null;
};

/** A labelled control. */
export const Field: FC<{ label: string; children: ReactNode; className?: string }> = ({ label, children, className }) => (
    <div className={cn('flex min-w-0 flex-col gap-2', className)}>
        <span className="text-sm font-medium">{label}</span>
        {children}
    </div>
);

/** A checkbox with an explanation. */
export const OptionRow: FC<{ checked: boolean; onChange: (on: boolean) => void; label: string; hint?: string; testId?: string; disabled?: boolean }> = ({ checked, onChange, label, hint, testId, disabled }) => (
    <label className="flex items-start gap-3 text-sm">
        <Checkbox className="mt-0.5" checked={checked} disabled={disabled} onCheckedChange={(on) => { onChange(on === true); }} data-testid={testId} />
        <span className="flex flex-col"><span>{label}</span>{hint && <span className="text-xs text-muted-foreground">{hint}</span>}</span>
    </label>
);

/** Props for a choice between a few options. */
export type ChoiceProps<T extends string> = { options: readonly { value: T; label: string; hint?: string }[]; value: T; onChange: (value: T) => void; label: string; testId: string };

/** A choice between a few options that are all visible. */
export function Choice<T extends string>({ options, value, onChange, label, testId }: ChoiceProps<T>): ReactNode {
    const name = useId();
    return (
        <fieldset className="flex flex-wrap gap-x-6 gap-y-3">
            <legend className="mb-2 text-sm font-medium">{label}</legend>
            {options.map(option => (
                <label key={option.value} className="flex items-start gap-2 text-sm">
                    <input type="radio" className="mt-1 accent-primary dark:[color-scheme:dark]" name={name} checked={option.value === value} onChange={() => { onChange(option.value); }} data-testid={`${testId}-${option.value}`} />
                    <span className="flex max-w-72 flex-col"><span>{option.label}</span>{option.hint && <span className="text-xs text-muted-foreground">{option.hint}</span>}</span>
                </label>
            ))}
        </fieldset>
    );
}

/** Asks to type a text before something that loses data. */
export const Confirmation: FC<{ label: string; value: string; onChange: (value: string) => void }> = ({ label, value, onChange }) => {
    const id = useId();
    return (
        <div className="flex flex-col gap-2">
            <Label htmlFor={id}>{label}</Label>
            <Input id={id} className="md:w-96" value={value} onChange={(event) => { onChange(event.target.value); }} autoComplete="off" data-testid="tool-confirmation" />
        </div>
    );
};

/** Props for the connection picker. */
export type ConnectionPickerProps = { connections: ToolConnections; value: string; onChange: (id: string) => void; label: string; testId?: string };

/** Picks a connection of the session. */
export const ConnectionPicker: FC<ConnectionPickerProps> = ({ connections, value, onChange, label, testId = 'tool-connection' }) => {
    const { t } = useTranslation('pages/tools');
    return (
        <Field label={label} className="w-full sm:w-96">
            <SearchSelect
                options={connections.profiles.map(profile => ({
                    value: profile.Id,
                    label: connections.labels.get(profile.Id) ?? profile.Id,
                    rightIcon: profile.ReadOnly ? <IconLock className="size-3" /> : undefined,
                }))}
                value={value}
                onChange={(id) => { if (id) onChange(id); }}
                placeholder={t('chooseConnection')}
                buttonClassName={`w-full ${ph.mask}`}
                buttonProps={{ 'data-testid': testId, 'aria-label': label }}
            />
        </Field>
    );
};

/** Props for the picker of one database. */
export type DatabasePickerProps = { databases: readonly ServerDatabase[]; loading: boolean; value: string; onChange: (name: string) => void; label: string; testId?: string };

/** Picks one database of a connection. */
export const DatabasePicker: FC<DatabasePickerProps> = ({ databases, loading, value, onChange, label, testId = 'tool-database' }) => {
    const { t } = useTranslation('pages/tools');
    return (
        <Field label={label} className="w-full sm:w-96">
            <SearchSelect
                options={databases.filter(database => database.CanAccess).map(database => ({ value: database.Name, label: database.Name }))}
                value={value}
                onChange={(name) => { if (name) onChange(name); }}
                disabled={loading}
                placeholder={loading ? t('loadingDatabases') : t('chooseDatabase')}
                buttonClassName={`w-full ${ph.mask}`}
                buttonProps={{ 'data-testid': testId, 'aria-label': label }}
            />
        </Field>
    );
};

/** Props for the list of databases. */
export type DatabaseListProps = { databases: readonly ServerDatabase[]; loading: boolean; selected: ReadonlySet<string>; onChange: (selected: ReadonlySet<string>) => void };

/** Picks any number of databases of a connection. */
export const DatabaseList: FC<DatabaseListProps> = ({ databases, loading, selected, onChange }) => {
    const { t } = useTranslation('pages/tools');
    const [search, setSearch] = useState('');
    const shown = useMemo(() => databases.filter(database => database.Name.toLowerCase().includes(search.trim().toLowerCase())), [databases, search]);
    const available = shown.filter(database => database.CanAccess);
    const all = available.length > 0 && available.every(database => selected.has(database.Name));
    const change = (names: string[], on: boolean) => {
        const next = new Set(selected);
        for (const name of names) {
            if (on) next.add(name);
            else next.delete(name);
        }
        onChange(next);
    };
    return (
        <div className="flex flex-col rounded-md border border-border" data-testid="tool-databases">
            <div className="flex flex-wrap items-center gap-3 border-b border-border px-3 py-2">
                <Checkbox checked={all} disabled={available.length === 0} onCheckedChange={(on) => { change(available.map(database => database.Name), on === true); }} aria-label={t('selectAllDatabases')} data-testid="tool-select-all" />
                <Input className="h-8 min-w-0 flex-1 basis-40" value={search} onChange={(event) => { setSearch(event.target.value); }} placeholder={t('searchDatabases')} aria-label={t('searchDatabases')} />
                <span className="text-xs text-muted-foreground">{t('selectedCount', { count: selected.size })}</span>
            </div>
            <ul className="max-h-72 overflow-y-auto">
                {shown.map(database => (
                    <li key={database.Name} className="border-b border-border last:border-b-0">
                        <label className={cn('flex items-center gap-3 px-3 py-2 text-sm', !database.CanAccess && 'text-muted-foreground')} data-testid="tool-database-row" data-database={database.Name}>
                            <Checkbox checked={selected.has(database.Name)} disabled={!database.CanAccess} onCheckedChange={(on) => { change([database.Name], on === true); }} />
                            <span className={`min-w-0 flex-1 break-all ${ph.mask}`}>{database.Name}</span>
                            <span className="text-xs text-muted-foreground">{database.CanAccess ? (database.Bytes != null && formatBytes(database.Bytes)) : t('noAccess')}</span>
                        </label>
                    </li>
                ))}
                {shown.length === 0 && <li className="px-3 py-4 text-sm text-muted-foreground">{loading ? t('loadingDatabases') : t('noDatabases')}</li>}
            </ul>
        </div>
    );
};

/** A header of a table; numbers are aligned to the right. */
export type Heading = { key: string; label: ReactNode; right?: boolean };

/** A table that scrolls sideways when it does not fit. */
export const PlainTable: FC<{ headings: readonly Heading[]; children: ReactNode; testId?: string; minWidth?: string }> = ({ headings, children, testId, minWidth = 'min-w-[44rem]' }) => (
    <div className="overflow-x-auto rounded-md border border-border" data-testid={testId}>
        <table className={cn('w-full text-left text-sm', minWidth)}>
            <thead className="text-xs text-muted-foreground">
                <tr className="border-b border-border">
                    {headings.map(heading => <th key={heading.key} scope="col" className={cn('whitespace-nowrap px-3 py-2 font-medium', heading.right && 'text-right')}>{heading.label}</th>)}
                </tr>
            </thead>
            <tbody className="[&>tr:last-child]:border-b-0 [&>tr]:border-b [&>tr]:border-border [&_td]:px-3 [&_td]:py-2 [&_td]:align-top">{children}</tbody>
        </table>
    </div>
);

/** One figure with its name. */
export const Figure: FC<{ label: string; value: ReactNode; warn?: boolean }> = ({ label, value, warn }) => (
    <div className="flex min-w-32 flex-1 flex-col gap-1 rounded-md border border-border px-3 py-2">
        <span className="text-xs text-muted-foreground">{label}</span>
        <span className={cn('text-base font-semibold tabular-nums', warn && 'text-destructive')}>{value}</span>
    </div>
);
