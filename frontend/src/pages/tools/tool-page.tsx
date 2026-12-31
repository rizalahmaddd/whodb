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

import { useQuery } from '@apollo/client/react';
import { Button, cn } from '@clidey/ux';
import type { SourceTaskKind } from '@graphql';
import { SourceTasksDocument } from '@graphql';
import type { FC, ReactNode } from 'react';
import { useSearchParams } from 'react-router-dom';
import { InternalPage } from '@/components/page';
import { InternalRoutes } from '@/config/routes';
import { useTranslation } from '@/hooks/use-translation';
import { ph } from '@/utils/privacy';
import { ErrorNote } from './parts';
import { TaskStatus, TaskView } from './task-view';
import { taskParam, useOpenTask } from './tools-api';
import type { ToolId } from './tools';

/** Lists earlier tasks of a tool. */
export const RecentTasks: FC<{ kinds: SourceTaskKind[] }> = ({ kinds }) => {
    const { t } = useTranslation('pages/tools');
    const openTask = useOpenTask();
    const { data, error } = useQuery(SourceTasksDocument, { variables: { kinds }, fetchPolicy: 'network-only' });
    const tasks = data?.SourceTasks ?? [];
    if (error) return <ErrorNote message={error.message} />;
    if (tasks.length === 0) return null;
    return (
        <section className="flex flex-col gap-2">
            <h2 className="text-sm font-semibold">{t('recent')}</h2>
            <ul className="rounded-md border border-border" data-testid="tool-recent">
                {tasks.map(task => (
                    <li key={task.Id} className="flex flex-wrap items-center gap-3 border-b border-border px-3 py-2 text-sm last:border-b-0">
                        <TaskStatus status={task.Status} />
                        <span className={ph.mask}>{task.Target ? `${task.Source} → ${task.Target}` : task.Source}</span>
                        {(!task.Detail || task.Databases.length > 0) && <span className={`max-w-80 truncate text-xs text-muted-foreground ${ph.mask}`} title={task.Databases.join(', ')} data-testid="tool-recent-databases">{task.Databases.length > 0 ? task.Databases.join(', ') : t('everyDatabase')}</span>}
                        {task.Detail && <span className={`max-w-80 truncate font-mono text-xs text-muted-foreground ${ph.mask}`}>{task.Detail}</span>}
                        <span className="text-xs text-muted-foreground">{new Date(task.CreatedAt).toLocaleString()}</span>
                        {task.Scheduled && <span className="text-xs text-muted-foreground">{t('scheduled')}</span>}
                        <Button className="ml-auto" size="sm" variant="outline" onClick={() => { openTask(task.Id); }}>{t('open')}</Button>
                    </li>
                ))}
            </ul>
        </section>
    );
};

/** Props for the frame of a tool. */
export type ToolPageProps = {
    tool: Exclude<ToolId, 'sync'>;
    /** Kinds of tasks listed below the tool. */
    kinds?: SourceTaskKind[];
    actions?: ReactNode;
    children: ReactNode;
};

/** The frame of a tool: its title, its form, and the task that is open. */
export const ToolPage: FC<ToolPageProps> = ({ tool, kinds, actions, children }) => {
    const { t } = useTranslation('pages/tools');
    const [searchParams, setSearchParams] = useSearchParams();
    const taskId = searchParams.get(taskParam);
    return (
        <InternalPage routes={[InternalRoutes.Tools.Overview, { ...InternalRoutes.Tools[tool], name: t(`tool.${tool}`) }]}>
            <div className="flex w-full min-w-0 flex-col gap-5 pb-8" data-testid={`tool-${tool}`}>
                {taskId && <TaskView key={taskId} id={taskId} onClose={() => { setSearchParams({}); }} />}
                {/* Stays mounted, so that what was filled in is still there after a task. */}
                <div className={cn('flex flex-col gap-5', taskId && 'hidden')}>
                    <div className="flex flex-wrap items-start gap-3">
                        <div className="min-w-0 flex-1 basis-72">
                            <h1 className="text-lg font-semibold">{t(`tool.${tool}`)}</h1>
                            <p className="text-sm text-muted-foreground">{t(`hint.${tool}`)}</p>
                        </div>
                        {actions}
                    </div>
                    {children}
                    {kinds && !taskId && <RecentTasks kinds={kinds} />}
                </div>
            </div>
        </InternalPage>
    );
};
