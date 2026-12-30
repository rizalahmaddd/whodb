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
import { Alert, AlertDescription, Button } from '@clidey/ux';
import { SourceSyncJobsDocument } from '@graphql';
import type { FC } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import { JobSides, JobStatus } from './job-view';

/** Lists earlier jobs of the logins this session holds. */
export const HistoryTab: FC<{ onOpen: (jobId: string) => void }> = ({ onOpen }) => {
    const { t } = useTranslation('pages/sync');
    const { data, loading, error } = useQuery(SourceSyncJobsDocument, { fetchPolicy: 'network-only' });
    if (loading) return <Loading />;
    if (error) return <Alert variant="destructive"><AlertDescription>{error.message}</AlertDescription></Alert>;
    const jobs = data?.SourceSyncJobs ?? [];
    if (jobs.length === 0) return <p className="text-sm text-muted-foreground">{t('historyEmpty')}</p>;
    return (
        <ul className="rounded-md border border-border" data-testid="sync-history">
            {jobs.map(job => (
                <li key={job.Id} className="flex flex-wrap items-center gap-3 border-b border-border px-3 py-2 last:border-b-0">
                    <JobStatus status={job.Status} />
                    <JobSides job={job} />
                    <span className="text-xs text-muted-foreground">{new Date(job.CreatedAt).toLocaleString()}</span>
                    <Button className="ml-auto" size="sm" variant="outline" onClick={() => { onOpen(job.Id); }}>{t('open')}</Button>
                </li>
            ))}
        </ul>
    );
};
