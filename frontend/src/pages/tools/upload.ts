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

import { CancelSourceBackupUploadDocument, FinishSourceBackupUploadDocument, StartSourceBackupUploadDocument } from '@graphql';
import { graphqlClient } from '@/config/graphql-client';
import { addAuthHeader } from '@/utils/auth-headers';
import { withBasePath } from '@/utils/base-path';

const partSize = 16 * 1024 * 1024;
const attempts = 3;

async function sendPart(id: string, offset: number, part: Blob, signal: AbortSignal): Promise<void> {
    const body = new FormData();
    body.append('part', part);
    const response = await fetch(withBasePath(`/api/source-backups/${encodeURIComponent(id)}/parts?offset=${offset}`), {
        method: 'POST', credentials: 'include', headers: addAuthHeader({}), body, signal,
    });
    if (!response.ok) throw new Error((await response.text()).trim());
}

/** Uploads a backup file in parts, because proxies limit the size of a request. */
export async function uploadBackup(connectionId: string, file: File, onProgress: (share: number) => void, signal: AbortSignal): Promise<void> {
    const { data } = await graphqlClient.mutate({ mutation: StartSourceBackupUploadDocument, variables: { connectionId, name: file.name } });
    if (!data) throw new Error('The server did not start the upload');
    const id = data.StartSourceBackupUpload;
    try {
        for (let offset = 0; offset < file.size; offset += partSize) {
            for (let attempt = 1; ; attempt += 1) {
                try {
                    // oxlint-disable-next-line no-await-in-loop -- the server appends the parts in order.
                    await sendPart(id, offset, file.slice(offset, offset + partSize), signal);
                    break;
                } catch (failure) {
                    if (signal.aborted || attempt === attempts) throw failure;
                }
            }
            onProgress(Math.min(1, (offset + partSize) / file.size));
        }
        signal.throwIfAborted();
        await graphqlClient.mutate({ mutation: FinishSourceBackupUploadDocument, variables: { id } });
    } catch (failure) {
        await graphqlClient.mutate({ mutation: CancelSourceBackupUploadDocument, variables: { id } }).catch(() => undefined);
        throw failure;
    }
}
