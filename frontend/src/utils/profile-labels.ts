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

import { SourceProfileLabelStrategy } from '@graphql';
import { findSourceTypeItem, type SourceTypeItem } from '@/config/source-types';
import type { LocalLoginProfile } from '@/store/auth';

/** Returns the name shown for a connection. */
export function getProfileLabel(profile: LocalLoginProfile, item: SourceTypeItem | undefined) {
    if (profile.Name) return profile.Name;
    if (profile.Saved) return profile.Id;
    if (item?.traits?.presentation.profileLabelStrategy === SourceProfileLabelStrategy.Hostname && profile.Hostname) {
        return profile.Hostname;
    }
    if (item?.traits?.presentation.profileLabelStrategy === SourceProfileLabelStrategy.Database && profile.Database) {
        return profile.Database;
    }
    if (profile.Hostname && profile.Username) {
        return `${profile.Hostname} [${profile.Username}]`;
    }
    if (profile.Database) {
        return profile.Database;
    }
    if (profile.Hostname) {
        return profile.Hostname;
    }
    return profile.Type;
}

/** Labels every profile. Labels that collide, such as servers sharing a host, get the port and database. */
export function getProfileLabels(profiles: LocalLoginProfile[], items: SourceTypeItem[]): Map<string, string> {
    const labels = profiles.map(profile => getProfileLabel(profile, findSourceTypeItem(items, profile.Type)));
    return new Map(profiles.map((profile, index) => {
        const label = labels[index];
        if (profile.Name || labels.filter(other => other === label).length === 1) return [profile.Id, label];
        const port = profile.Advanced.find(value => value.Key === "Port")?.Value;
        const details = [port, profile.Database].filter(Boolean).join("/");
        return [profile.Id, details ? `${label} (${details})` : label];
    }));
}
