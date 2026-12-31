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

import { Alert, AlertDescription, Progress } from '@clidey/ux';
import type { SourceSyncJobFieldsFragment } from '@graphql';
import { SourceProgressStage } from '@graphql';
import type { FC } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import { formatDuration, formatRatio } from '@/pages/tools/tools-api';
import { ph } from '@/utils/privacy';
import { formatBytes } from './sync-api';

/** How far running work is, as the API returns it. */
export type WorkState = NonNullable<SourceSyncJobFieldsFragment['Progress']>;

/** Animated mark for whatever is being worked on right now. */
export const Working: FC = () => <span aria-hidden="true" className="inline-block size-3.5 shrink-0 animate-spin rounded-full border-2 border-primary border-t-transparent motion-reduce:animate-pulse" />;

/** Tells that the numbers on the page are not the latest ones. */
export const Reconnecting: FC = () => {
    const { t } = useTranslation('pages/sync');
    return <Alert variant="warning" data-testid="work-reconnecting"><AlertDescription>{t('reconnecting')}</AlertDescription></Alert>;
};

const statementStages = new Set([SourceProgressStage.Structure, SourceProgressStage.Finish]);

/** Tells in words and with a bar what running work is doing. */
export const WorkProgress: FC<{ progress: WorkState | null | undefined; seconds: number; bar?: boolean }> = ({ progress, seconds, bar = true }) => {
    const { t } = useTranslation('pages/sync');
    const facts = progress ? [
        progress.Rows > 0 && (progress.RowsTotal === 0
            ? t('progressRows', { rows: progress.Rows.toLocaleString() })
            : t(progress.Stage === SourceProgressStage.Compare ? 'progressRowsEstimated' : 'progressRowsOf', { rows: progress.Rows.toLocaleString(), total: progress.RowsTotal.toLocaleString() })),
        progress.Tables > 0 && t('progressTables', { done: progress.TablesDone, count: progress.Tables }),
        // Between these stages the rows are what moves.
        statementStages.has(progress.Stage) && progress.Statements > 0 && t('progressStatements', { done: progress.StatementsDone, count: progress.Statements }),
        progress.Bytes > 0 && t('progressBytes', { size: formatBytes(progress.Bytes) }),
    ].filter(Boolean) : [];
    const known = progress != null && progress.Share > 0;
    return (
        <div className="flex min-w-0 flex-col gap-2 text-sm" data-testid="work-progress" data-stage={progress?.Stage}>
            <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                <span className="break-all">{progress?.Table ? t(`stageTable.${progress.Stage}`, { table: <span className={`font-medium ${ph.mask}`}>{progress.Table}</span> }) : t(progress ? `stage.${progress.Stage}` : 'working')}</span>
                <span className="ml-auto text-xs tabular-nums text-muted-foreground" data-testid="work-elapsed">
                    {known && `${formatRatio(progress.Share)} · `}{t('elapsed', { time: formatDuration(Math.max(1, Math.floor(seconds))) })}
                </span>
            </div>
            {bar && (known ? <Progress value={100 * progress.Share} /> : <Progress indeterminate />)}
            {facts.length > 0 && <p className="text-xs tabular-nums text-muted-foreground">{facts.join(' · ')}</p>}
        </div>
    );
};
