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

import { Alert, AlertDescription, Button, cn, IconUpDown, Tabs, TabsContent, TabsList, TabsTrigger } from '@clidey/ux';
import type { FC } from 'react';
import { useCallback, useMemo, useState } from 'react';
import { useLocation, useNavigate, useSearchParams } from 'react-router-dom';
import { InternalPage } from '@/components/page';
import { findSourceTypeItem } from '@/config/source-types';
import { InternalRoutes } from '@/config/routes';
import { useTranslation } from '@/hooks/use-translation';
import { useSourceTypeItems } from '@/hooks/useSourceCatalog';
import { Choice } from '@/pages/tools/parts';
import { TaskView } from '@/pages/tools/task-view';
import { fromTask, taskParam } from '@/pages/tools/tools-api';
import { useAppSelector } from '@/store/hooks';
import { getProfileLabels } from '@/utils/profile-labels';
import { AllDatabases } from './all-databases';
import { DataTab } from './data-tab';
import { HistoryTab } from './history-tab';
import { JobView } from './job-view';
import type { SyncProfile } from './profile-menu';
import { ProfileMenu } from './profile-menu';
import { QueryTab } from './query-tab';
import { SidePicker } from './side-picker';
import { StructureTab } from './structure-tab';
import type { DataSetup, SyncSide, SyncSides } from './sync-api';
import { emptyDataSetup } from './sync-api';

const jobParam = 'job';
type Scope = 'one' | 'all';

/** Compares two databases and syncs structure and data from one to the other. */
export const SyncPage: FC = () => {
    const { t } = useTranslation('pages/sync');
    const current = useAppSelector(state => state.auth.current);
    const allProfiles = useAppSelector(state => state.auth.profiles);
    const { items } = useSourceTypeItems();
    const navigate = useNavigate();
    const openedFromTask = useLocation().state === fromTask;
    const [searchParams, setSearchParams] = useSearchParams();
    const [from, setFrom] = useState<SyncSide>({ ConnectionId: current?.Id ?? '', Database: current?.Database ?? '' });
    const [to, setTo] = useState<SyncSide>({ ConnectionId: '', Database: '' });
    const [scope, setScope] = useState<Scope>('one');
    const [tab, setTab] = useState('structure');
    const [setup, setSetup] = useState<DataSetup>(emptyDataSetup);

    const profiles = useMemo(
        () => allProfiles.filter(profile => profile.Connected && findSourceTypeItem(items, profile.Type)?.traits?.query.supportsSync),
        [allProfiles, items],
    );
    const labels = useMemo(() => getProfileLabels(profiles, items), [items, profiles]);
    const isLocked = useCallback((id: string) => profiles.some(profile => profile.Id === id && profile.ReadOnly), [profiles]);
    const same = from.ConnectionId === to.ConnectionId && from.Database === to.Database;
    const sides = useMemo<SyncSides | undefined>(
        () => from.ConnectionId && from.Database && to.ConnectionId && to.Database && !same ? { from, to } : undefined,
        [from, same, to],
    );
    const sidesKey = JSON.stringify(sides);
    const targetLocked = isLocked(to.ConnectionId);

    const jobId = searchParams.get(jobParam);
    const taskId = searchParams.get(taskParam);
    const openTask = useCallback((id: string) => { setSearchParams({ [taskParam]: id }); }, [setSearchParams]);
    const openJob = useCallback((id: string) => { setSearchParams({ [jobParam]: id }); }, [setSearchParams]);

    const loadProfile = (profile: SyncProfile) => {
        setFrom({ ConnectionId: profile.Source.ConnectionId, Database: profile.Source.Database });
        setTo({ ConnectionId: profile.Target.ConnectionId, Database: profile.Target.Database });
        setSetup({ ...emptyDataSetup, ...JSON.parse(profile.Setup) as Partial<DataSetup> });
        setScope('one');
        setTab('data');
    };
    const closeJob = () => {
        if (openedFromTask) void navigate(-1);
        else setSearchParams({});
    };
    const closeTask = () => { setSearchParams({}); };

    const needSides = <p className="text-sm text-muted-foreground" data-testid="sync-choose-sides">{same && to.Database ? t('sameDatabase') : t('chooseBoth')}</p>;

    const allDatabases = !from.ConnectionId || !to.ConnectionId || from.ConnectionId === to.ConnectionId
        ? <p className="text-sm text-muted-foreground" data-testid="sync-choose-sides">{from.ConnectionId && from.ConnectionId === to.ConnectionId ? t('scopeAllSameConnection') : t('chooseConnections')}</p>
        : <AllDatabases key={`${from.ConnectionId} ${to.ConnectionId}`} fromId={from.ConnectionId} toId={to.ConnectionId} targetLocked={targetLocked} onStarted={openTask} showRecent={!taskId} />;

    return (
        <InternalPage routes={[InternalRoutes.Tools.Overview, InternalRoutes.Sync]}>
            <div className="flex w-full min-w-0 flex-col gap-5 pb-8" data-testid="sync-page">
                {jobId ? <JobView key={jobId} id={jobId} isLocked={isLocked} onClose={closeJob} /> : (
                    <>
                        {taskId && <TaskView key={taskId} id={taskId} onClose={closeTask} />}
                        <div className={cn('flex flex-col gap-5', taskId && 'hidden')}>
                        <div className="flex flex-wrap items-start gap-3">
                            <div className="min-w-0 flex-1">
                                <h1 className="text-lg font-semibold">{t('title')}</h1>
                                <p className="text-sm text-muted-foreground">{t('description')}</p>
                            </div>
                            <ProfileMenu sides={sides} setup={JSON.stringify(setup)} onLoad={loadProfile} />
                        </div>
                        <div className="flex flex-wrap items-end gap-4 rounded-md border border-border p-4">
                            <SidePicker side="source" wholeServer={scope === 'all'} label={t('source')} profiles={profiles} labels={labels} value={from} onChange={setFrom} />
                            <Button variant="outline" size="icon" onClick={() => { setFrom(to); setTo(from); }} aria-label={t('swap')} title={t('swap')} data-testid="sync-swap">
                                <IconUpDown className="size-4 rotate-90" />
                            </Button>
                            <SidePicker side="target" wholeServer={scope === 'all'} label={t('target')} profiles={profiles} labels={labels} value={to} onChange={setTo} />
                        </div>
                        <Choice label={t('scope')} value={scope} onChange={setScope} testId="sync-scope" options={[{ value: 'one', label: t('scopeOne') }, { value: 'all', label: t('scopeAll') }]} />
                        {targetLocked && <Alert variant="info"><AlertDescription>{t('targetLocked')}</AlertDescription></Alert>}
                        {scope === 'all' ? allDatabases : <Tabs value={tab} onValueChange={setTab}>
                            <TabsList>
                                <TabsTrigger value="structure" data-testid="sync-tab-structure">{t('tabStructure')}</TabsTrigger>
                                <TabsTrigger value="data" data-testid="sync-tab-data">{t('tabData')}</TabsTrigger>
                                <TabsTrigger value="query" data-testid="sync-tab-query">{t('tabQuery')}</TabsTrigger>
                                <TabsTrigger value="history" data-testid="sync-tab-history">{t('tabHistory')}</TabsTrigger>
                            </TabsList>
                            <TabsContent value="structure" className="pt-4">{sides ? <StructureTab key={sidesKey} sides={sides} targetLocked={targetLocked} onStarted={openJob} /> : needSides}</TabsContent>
                            <TabsContent value="data" className="pt-4">{sides ? <DataTab key={sidesKey} sides={sides} targetLocked={targetLocked} setup={setup} onSetupChange={setSetup} onStarted={openJob} /> : needSides}</TabsContent>
                            <TabsContent value="query" className="pt-4">{sides ? <QueryTab key={sidesKey} sides={sides} /> : needSides}</TabsContent>
                            <TabsContent value="history" className="pt-4"><HistoryTab onOpen={openJob} /></TabsContent>
                        </Tabs>}
                        </div>
                    </>
                )}
            </div>
        </InternalPage>
    );
};
