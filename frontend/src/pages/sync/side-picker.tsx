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

import { IconLock, SearchSelect } from '@clidey/ux';
import type { FC } from 'react';
import { useMemo } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import type { LocalLoginProfile } from '@/store/auth';
import { ph } from '@/utils/privacy';
import type { SyncSide } from './sync-api';
import { useConnectionDatabases } from './sync-api';

/** Props for one side of the sync. */
export type SidePickerProps = {
    side: 'source' | 'target';
    /** Leaves out the database, to work with all of them. */
    wholeServer: boolean;
    label: string;
    profiles: LocalLoginProfile[];
    labels: Map<string, string>;
    value: SyncSide;
    onChange: (value: SyncSide) => void;
};

/** Picks a connection of the session and one of its databases. */
export const SidePicker: FC<SidePickerProps> = ({ side, wholeServer, label, profiles, labels, value, onChange }) => {
    const { t } = useTranslation('pages/sync');
    const profile = profiles.find(candidate => candidate.Id === value.ConnectionId);
    const { databases, loading, error } = useConnectionDatabases(profile);
    const databaseOptions = useMemo(() => databases.map(name => ({ value: name, label: name })), [databases]);

    return (
        <fieldset className="flex min-w-0 flex-1 basis-72 flex-col gap-2">
            <legend className="mb-2 flex items-center gap-2 text-sm font-medium">
                {label}
                {profile?.ReadOnly && (
                    <span className="flex items-center gap-1 text-xs font-normal text-muted-foreground" data-testid={`sync-${side}-locked`}>
                        <IconLock className="size-3" />{t('locked')}
                    </span>
                )}
            </legend>
            <div className="flex flex-wrap gap-2">
                <SearchSelect
                    className="min-w-0 flex-1 basis-36"
                    options={profiles.map(candidate => ({ value: candidate.Id, label: labels.get(candidate.Id) ?? candidate.Id }))}
                    value={value.ConnectionId}
                    onChange={(id) => { onChange({ ConnectionId: id, Database: profiles.find(candidate => candidate.Id === id)?.Database ?? '' }); }}
                    placeholder={t('chooseConnection')}
                    buttonClassName={`w-full ${ph.mask}`}
                    buttonProps={{ 'data-testid': `sync-${side}-connection`, 'aria-label': t('connectionOf', { side: label }) }}
                />
                {!wholeServer && <SearchSelect
                    className="min-w-0 flex-1 basis-36"
                    options={databaseOptions}
                    value={value.Database}
                    onChange={(database) => { if (database) onChange({ ...value, Database: database }); }}
                    disabled={!profile || loading}
                    placeholder={loading ? t('loadingDatabases') : t('chooseDatabase')}
                    buttonClassName={`w-full ${ph.mask}`}
                    buttonProps={{ 'data-testid': `sync-${side}-database`, 'aria-label': t('databaseOf', { side: label }) }}
                />}
            </div>
            {error && <p className="text-xs text-destructive" role="alert">{error}</p>}
        </fieldset>
    );
};
