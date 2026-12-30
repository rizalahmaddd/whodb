/**
 * Copyright 2025 Clidey, Inc.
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

import { SourceConnectionsDocument, type SourceConnectionsQuery, SourceProfilesDocument } from '@graphql';
import { graphqlClient } from '../config/graphql-client';
import { type LocalLoginProfile, normalizeProfile, withDatabase } from '../store/auth';
import { connectionHeaders } from './auth-headers';
import { createProfilePayload, createProfilePayloadFromSourceProfile } from './source-credentials';
import { pruneLastUsedConnection, readLastUsedConnection } from './tab-connection';

function profileFromConnection(connection: SourceConnectionsQuery['SourceConnections'][number]): LocalLoginProfile {
    const values = [
        { Key: 'Hostname', Value: connection.Hostname },
        { Key: 'Port', Value: connection.Port },
        { Key: 'Username', Value: connection.Username },
        { Key: 'Database', Value: connection.Database },
    ].filter(value => value.Value !== '');
    return normalizeProfile(createProfilePayload(connection.Id, connection.SourceType, values, {
        SSLConfigured: connection.SSLConfigured,
    }));
}

/**
 * Loads every profile the browser session can switch to: the connections it
 * holds, followed by preconfigured profiles that have not been opened yet.
 * Connections come back on the database last selected on them. Rejects when there is no session.
 */
export async function loadSessionProfiles(): Promise<LocalLoginProfile[]> {
    const [{ data: session }, { data: configured }] = await Promise.all([
        graphqlClient.query({ query: SourceConnectionsDocument, context: { headers: connectionHeaders('') } }),
        graphqlClient.query({ query: SourceProfilesDocument }),
    ]);
    const connections = session?.SourceConnections ?? [];
    const sourceProfiles = configured?.SourceProfiles ?? [];

    pruneLastUsedConnection(connections.map(connection => connection.Id));
    const { databases } = readLastUsedConnection();
    const connected = connections.map(connection => {
        const sourceProfile = sourceProfiles.find(profile => profile.Id === connection.Id);
        const profile = sourceProfile
            ? normalizeProfile(createProfilePayloadFromSourceProfile(sourceProfile))
            : profileFromConnection(connection);
        return { ...withDatabase(profile, databases[connection.Id] ?? profile.Database), Name: connection.Name, ReadOnly: connection.ReadOnly, Connected: true };
    });
    const unopened = sourceProfiles
        .filter(profile => !connections.some(connection => connection.Id === profile.Id))
        .map(profile => ({ ...normalizeProfile(createProfilePayloadFromSourceProfile(profile)), Connected: false }));
    return [...connected, ...unopened];
}
