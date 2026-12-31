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

import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from '@clidey/ux';
import type { SourceTaskInput } from '@graphql';
import { SourceSyncTriggerPolicy } from '@graphql';
import type { FC } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { Field, OptionRow } from './parts';

/** What a sync of several databases writes. */
export type SyncChoices = { structure: boolean; insert: boolean; update: boolean; remove: boolean; backup: boolean; triggers: SourceSyncTriggerPolicy };

/** Adds what is missing and changes nothing else. */
export const safeChoices: SyncChoices = { structure: true, insert: true, update: false, remove: false, backup: true, triggers: SourceSyncTriggerPolicy.Skip };

/** Reports whether anything would be written. */
export const syncWrites = (choices: SyncChoices): boolean => choices.structure || choices.insert || choices.update || choices.remove;

/** Turns the choices into the fields of a task. */
export function syncInput(choices: SyncChoices): Pick<SourceTaskInput, 'Structure' | 'Data'> {
    const { structure, insert, update, remove, backup, triggers } = choices;
    return {
        Structure: structure,
        Data: insert || update || remove ? { Insert: insert, Update: update, Delete: remove, Backup: backup && (update || remove), Triggers: triggers } : undefined,
    };
}

/** Chooses what a sync of several databases writes. */
export const SyncOptions: FC<{ value: SyncChoices; onChange: (value: SyncChoices) => void }> = ({ value, onChange }) => {
    const { t } = useTranslation('pages/tools');
    const { t: syncText } = useTranslation('pages/sync');
    const data = value.insert || value.update || value.remove;
    return (
        <div className="flex flex-col gap-4">
            <div className="grid gap-3 md:grid-cols-2">
                <OptionRow checked={value.structure} onChange={(structure) => { onChange({ ...value, structure }); }} label={t('syncStructure')} hint={t('syncStructureHint')} testId="sync-all-structure" />
                <OptionRow checked={value.insert} onChange={(insert) => { onChange({ ...value, insert }); }} label={t('syncInsert')} hint={syncText('writeInsertHint')} testId="sync-all-insert" />
                <OptionRow checked={value.update} onChange={(update) => { onChange({ ...value, update }); }} label={t('syncUpdate')} hint={syncText('writeUpdateHint')} testId="sync-all-update" />
                <OptionRow checked={value.remove} onChange={(remove) => { onChange({ ...value, remove }); }} label={t('syncDelete')} hint={syncText('writeDeleteHint')} testId="sync-all-delete" />
                {(value.update || value.remove) && <OptionRow checked={value.backup} onChange={(backup) => { onChange({ ...value, backup }); }} label={syncText('writeBackup')} hint={syncText('writeBackupHint')} testId="sync-all-backup" />}
            </div>
            {data && (
                <Field label={t('triggersLabel')}>
                    <Select value={value.triggers} onValueChange={(triggers) => { onChange({ ...value, triggers: triggers as SourceSyncTriggerPolicy }); }}>
                        <SelectTrigger className="w-full md:w-96" aria-label={t('triggersLabel')} data-testid="sync-all-triggers"><SelectValue /></SelectTrigger>
                        <SelectContent>{Object.values(SourceSyncTriggerPolicy).map(policy => <SelectItem key={policy} value={policy}>{syncText(`triggers.${policy}`)}</SelectItem>)}</SelectContent>
                    </Select>
                    <p className="text-xs text-muted-foreground">{syncText(`triggersHint.${value.triggers}`)}</p>
                </Field>
            )}
        </div>
    );
};
