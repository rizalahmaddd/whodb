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

import { IconBackup, IconChartBar, IconCopy, IconGauge, IconSchedule, IconSearch, IconSync, IconTerminal, IconTimer, IconUsers } from '@clidey/ux';
import type { ComponentType } from 'react';

/** Identifies a tool in routes, translations, and test ids. */
export type ToolId = 'sync' | 'backup' | 'clone' | 'activity' | 'health' | 'queries' | 'users' | 'search' | 'script' | 'schedules';

/** A tool in the menu. */
export type Tool = { id: ToolId; path: string; Icon: ComponentType<{ className?: string }> };

/** Path of the page that lists every tool. */
export const toolsPath = '/tools';

/** Every tool, in the order of the menu. Their names and hints are in pages/tools. */
export const tools: readonly Tool[] = [
    { id: 'sync', path: '/sync', Icon: IconSync },
    { id: 'backup', path: `${toolsPath}/backup`, Icon: IconBackup },
    { id: 'clone', path: `${toolsPath}/clone`, Icon: IconCopy },
    { id: 'activity', path: `${toolsPath}/activity`, Icon: IconGauge },
    { id: 'health', path: `${toolsPath}/health`, Icon: IconChartBar },
    { id: 'queries', path: `${toolsPath}/slow-queries`, Icon: IconTimer },
    { id: 'users', path: `${toolsPath}/users`, Icon: IconUsers },
    { id: 'search', path: `${toolsPath}/search`, Icon: IconSearch },
    { id: 'script', path: `${toolsPath}/run-sql`, Icon: IconTerminal },
    { id: 'schedules', path: `${toolsPath}/schedules`, Icon: IconSchedule },
];
