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

import { skipToken, useQuery } from '@apollo/client/react';
import { Button, cn, IconChevronRight as ChevronRightIcon, Popover, PopoverContent, PopoverTrigger, SearchInput, toast } from '@clidey/ux';
import { GetSchemaDocument, SourceFieldOptionsDocument } from '@graphql';
import type { FC, ReactNode } from 'react';
import { cloneElement, useMemo, useState } from 'react';
import { useLocation } from 'react-router-dom';
import { useAppSelector } from '../store/hooks';
import { useSourceContract } from '../hooks/useSourceContract';
import { useSourceTypeItem, useSourceTypeItems } from '../hooks/useSourceCatalog';
import { Loading } from './loading';
import { WhoDBChatIcon } from './whodb-chat-icon';
import { useConnectionNavigation } from '@/hooks/use-connection-navigation';
import { useTranslation } from '@/hooks/use-translation';
import { getProfileLabels } from '@/utils/profile-labels';
import { buildSourceSchemaQuery } from '@/utils/source-refs';
import { ph } from '@/utils/privacy';

type Option = { value: string; label: string };

const searchableFrom = 8;
const segmentClass = 'h-6 gap-1 rounded px-1.5 text-xs font-normal text-muted-foreground hover:text-foreground';

const Options: FC<{ options: Option[]; loading?: boolean; value: string; onChoose: (value: string) => void }> = ({ options, loading, value, onChoose }) => {
    const { t } = useTranslation('components/connection-context');
    const [search, setSearch] = useState('');
    const found = options.filter(option => option.label.toLowerCase().includes(search.trim().toLowerCase()));
    if (loading && options.length === 0) return <Loading size="sm" />;
    return (
        <div className="flex flex-col gap-1">
            {options.length >= searchableFrom && <SearchInput autoFocus value={search} onChange={(event) => { setSearch(event.target.value); }} placeholder={t('search')} aria-label={t('search')} />}
            <div className={cn('flex max-h-72 flex-col overflow-y-auto', ph.mask)}>
                {found.map(option => (
                    <Button
                        key={option.value}
                        size="sm"
                        variant={option.value === value ? 'secondary' : 'ghost'}
                        className="shrink-0 justify-start font-normal"
                        aria-current={option.value === value || undefined}
                        data-testid="context-option"
                        data-value={option.value}
                        onClick={() => { onChoose(option.value); }}
                    >
                        <span className="truncate">{option.label}</span>
                    </Button>
                ))}
                {found.length === 0 && <p className="p-2 text-xs text-muted-foreground">{t('noResults')}</p>}
            </div>
        </div>
    );
};

const Segment: FC<{ kind: string; label: string; title: string; icon?: ReactNode; children: (close: () => void) => ReactNode }> = ({ kind, label, title, icon, children }) => {
    const [open, setOpen] = useState(false);
    return (
        <Popover open={open} onOpenChange={setOpen}>
            <PopoverTrigger>
                <Button variant="ghost" size="sm" className={segmentClass} title={title} aria-label={`${title}: ${label}`} data-testid={`context-${kind}`}>
                    {icon}
                    <span className="max-w-56 truncate">{label}</span>
                    <WhoDBChatIcon name="chevron-down" className="size-3 opacity-50" />
                </Button>
            </PopoverTrigger>
            <PopoverContent align="start" className="w-64 p-1.5">{children(() => { setOpen(false); })}</PopoverContent>
        </Popover>
    );
};

const DatabaseOptions: FC<{ sourceType: string; value: string; onChoose: (value: string) => void }> = ({ sourceType, value, onChoose }) => {
    const { data, loading } = useQuery(SourceFieldOptionsDocument, { variables: { sourceType } });
    return <Options options={(data?.SourceFieldOptions ?? []).map(name => ({ value: name, label: name }))} loading={loading} value={value} onChoose={onChoose} />;
};

const SchemaOptions: FC<{ value: string; onChoose: (value: string) => void }> = ({ value, onChoose }) => {
    const current = useAppSelector(state => state.auth.current);
    const { item } = useSourceContract(current?.Type);
    const variables = useMemo(() => buildSourceSchemaQuery(item, current), [current, item]);
    const { data, loading } = useQuery(GetSchemaDocument, current ? { variables } : skipToken);
    return <Options options={(data?.Schema ?? []).map(({ Name }) => ({ value: Name, label: Name }))} loading={loading} value={value} onChoose={onChoose} />;
};

/** Shows where this tab is connected. Each part switches to another one. */
export const ConnectionContext: FC = () => {
    const { t } = useTranslation('components/connection-context');
    const current = useAppSelector(state => state.auth.current);
    const profiles = useAppSelector(state => state.auth.profiles);
    const schema = useAppSelector(state => state.database.schema);
    const { supportsSchema, supportsDatabaseSwitching } = useSourceContract(current?.Type);
    const { item } = useSourceTypeItem(current?.Type);
    const { items } = useSourceTypeItems();
    const { changeConnection, changeDatabase, changeSchema } = useConnectionNavigation(t('switchFailed'));
    const labels = useMemo(() => getProfileLabels(profiles, items), [profiles, items]);
    const table = (useLocation().state as { unit?: { Name?: string } } | undefined)?.unit?.Name;

    if (!current) return null;

    const connection = labels.get(current.Id) ?? current.Hostname;
    const copyTable = async (name: string) => {
        try {
            await navigator.clipboard.writeText(name);
            toast.success(t('copied', { name }));
        } catch {
            toast.error(t('copyFailed'));
        }
    };
    const choose = (selected: string, change: (value: string) => unknown, close: () => void) => (value: string) => {
        close();
        if (value !== selected) void change(value);
    };

    const segments: ReactNode[] = [];
    if (connection) {
        segments.push(
            <Segment key="connection" kind="connection" label={connection} title={t('switchConnection')} icon={item?.icon && cloneElement(item.icon, { className: 'w-3.5 h-3.5 shrink-0 text-primary' })}>
                {close => <Options options={profiles.map(profile => ({ value: profile.Id, label: labels.get(profile.Id) ?? profile.Id }))} value={current.Id} onChoose={choose(current.Id, changeConnection, close)} />}
            </Segment>,
        );
    }
    if (supportsDatabaseSwitching && current.Database) {
        segments.push(
            <Segment key="database" kind="database" label={current.Database} title={t('switchDatabase')}>
                {close => <DatabaseOptions sourceType={current.Type} value={current.Database} onChoose={choose(current.Database, changeDatabase, close)} />}
            </Segment>,
        );
    }
    if (supportsSchema && schema) {
        segments.push(
            <Segment key="schema" kind="schema" label={schema} title={t('switchSchema')}>
                {close => <SchemaOptions value={schema} onChoose={choose(schema, changeSchema, close)} />}
            </Segment>,
        );
    }
    if (table) {
        const name = supportsSchema && schema ? `${schema}.${table}` : table;
        segments.push(
            <Button key="table" variant="ghost" size="sm" className={segmentClass} title={t('copyTable')} aria-label={`${t('copyTable')}: ${name}`} onClick={() => { void copyTable(name); }} data-testid="context-table">
                <span className="max-w-56 truncate">{table}</span>
                <WhoDBChatIcon name="copy" className="size-3 opacity-50" />
            </Button>,
        );
    }
    if (segments.length === 0) return null;

    return (
        <nav className="flex w-fit max-w-full flex-wrap items-center rounded-md bg-muted/50 px-1 dark:bg-muted/30" aria-label={t('label')} data-testid="connection-context">
            {segments.map((segment, index) => (
                // eslint-disable-next-line react/no-array-index-key
                <span key={index} className="flex min-w-0 items-center">
                    {index > 0 && <ChevronRightIcon className="size-3 shrink-0 text-muted-foreground opacity-40" />}
                    {segment}
                </span>
            ))}
        </nav>
    );
};
