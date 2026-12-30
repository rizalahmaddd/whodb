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
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, IconTrash, Input, toast } from '@clidey/ux';
import type { SourceSyncProfilesQuery } from '@graphql';
import { DeleteSourceSyncProfileDocument, SaveSourceSyncProfileDocument, SourceSyncProfilesDocument } from '@graphql';
import type { FC, FormEvent } from 'react';
import { useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import type { SyncSides } from './sync-api';
import { errorMessage } from './sync-api';

/** A saved sync setup. */
export type SyncProfile = SourceSyncProfilesQuery['SourceSyncProfiles'][number];

/** Props for the saved setups. */
export type ProfileMenuProps = { sides: SyncSides | undefined; setup: string; onLoad: (profile: SyncProfile) => void };

/** Saves the current setup and loads earlier ones. */
export const ProfileMenu: FC<ProfileMenuProps> = ({ sides, setup, onLoad }) => {
    const { t } = useTranslation('pages/sync');
    const { data, refetch } = useQuery(SourceSyncProfilesDocument, { fetchPolicy: 'network-only' });
    const [save, saving] = useMutation(SaveSourceSyncProfileDocument);
    const [remove] = useMutation(DeleteSourceSyncProfileDocument);
    const [open, setOpen] = useState(false);
    const [name, setName] = useState('');
    const profiles = data?.SourceSyncProfiles ?? [];

    const handleSave = async (event: FormEvent) => {
        event.preventDefault();
        if (!sides || !name.trim()) return;
        try {
            await save({ variables: { ...sides, name: name.trim(), setup } });
            setName('');
            await refetch();
        } catch (error) {
            toast.error(errorMessage(error));
        }
    };

    const handleRemove = async (id: string) => {
        try {
            await remove({ variables: { id } });
            await refetch();
        } catch (error) {
            toast.error(errorMessage(error));
        }
    };

    return (
        <>
            <Button variant="outline" size="sm" onClick={() => { setOpen(true); }} data-testid="sync-profiles">{t('savedSetups', { count: profiles.length })}</Button>
            <Dialog open={open} onOpenChange={setOpen}>
                <DialogContent className="sm:max-w-lg">
                    <DialogHeader>
                        <DialogTitle>{t('savedSetupsTitle')}</DialogTitle>
                        <DialogDescription>{t('savedSetupsDescription')}</DialogDescription>
                    </DialogHeader>
                    {profiles.length > 0 && (
                        <ul className="max-h-72 overflow-y-auto rounded-md border border-border">
                            {profiles.map(profile => (
                                <li key={profile.Id} className="flex items-center gap-2 border-b border-border px-3 py-2 text-sm last:border-b-0" data-testid="sync-profile">
                                    <div className="min-w-0 flex-1">
                                        <p className="truncate font-medium">{profile.Name}</p>
                                        <p className="truncate text-xs text-muted-foreground">{profile.Source.Label} / {profile.Source.Database} → {profile.Target.Label} / {profile.Target.Database}</p>
                                    </div>
                                    <Button size="sm" variant="outline" onClick={() => { onLoad(profile); setOpen(false); }}>{t('load')}</Button>
                                    <Button size="icon" variant="ghost" aria-label={t('deleteSetup', { name: profile.Name })} onClick={() => { void handleRemove(profile.Id); }}><IconTrash className="size-4" /></Button>
                                </li>
                            ))}
                        </ul>
                    )}
                    <form onSubmit={(event) => { void handleSave(event); }}>
                        <DialogFooter className="flex-row">
                            <Input value={name} maxLength={100} onChange={(event) => { setName(event.target.value); }} placeholder={t('setupName')} aria-label={t('setupName')} data-testid="sync-profile-name" />
                            <Button type="submit" disabled={!sides || !name.trim() || saving.loading} data-testid="sync-profile-save">{t('save')}</Button>
                        </DialogFooter>
                    </form>
                </DialogContent>
            </Dialog>
        </>
    );
};
