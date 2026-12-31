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

import { cn, IconChevronDown, IconGridAlt, SidebarMenuAction, SidebarMenuButton, SidebarMenuItem, SidebarMenuSub, SidebarMenuSubButton, SidebarMenuSubItem } from '@clidey/ux';
import type { FC } from 'react';
import { useState } from 'react';
import { Link } from 'react-router-dom';
import { useTranslation } from '@/hooks/use-translation';
import { tools, toolsPath } from '@/pages/tools/tools';

const storageKey = 'whodb.sidebar.tools';

/** The tools menu of the sidebar: a page for all tools and one entry for each. */
export const ToolsNav: FC<{ open: boolean; pathname: string }> = ({ open, pathname }) => {
    const { t } = useTranslation('pages/tools');
    const [expanded, setExpanded] = useState(() => localStorage.getItem(storageKey) !== 'closed');
    const toggle = () => {
        localStorage.setItem(storageKey, expanded ? 'closed' : 'open');
        setExpanded(!expanded);
    };
    const inside = pathname === toolsPath || tools.some(tool => tool.path === pathname);
    return (
        <SidebarMenuItem data-testid="sidebar-tools">
            <SidebarMenuButton asChild tooltip={open ? undefined : t('title')} isActive={pathname === toolsPath || (inside && (!open || !expanded))}>
                <Link to={toolsPath} aria-label={open ? undefined : t('title')} aria-current={pathname === toolsPath ? 'page' : undefined} className={cn('flex w-full items-center gap-2', pathname === toolsPath && 'font-bold')}>
                    <IconGridAlt className="size-4" />
                    {open && <span>{t('title')}</span>}
                </Link>
            </SidebarMenuButton>
            {open && (
                <SidebarMenuAction onClick={toggle} aria-expanded={expanded} aria-label={expanded ? t('collapseTools') : t('expandTools')} data-testid="sidebar-tools-toggle">
                    <IconChevronDown className={cn('transition-transform', !expanded && '-rotate-90')} />
                </SidebarMenuAction>
            )}
            {open && expanded && (
                <SidebarMenuSub className="mr-0 pr-0">
                    {tools.map(({ id, path, Icon }) => (
                        <SidebarMenuSubItem key={id}>
                            <SidebarMenuSubButton asChild isActive={pathname === path}>
                                <Link to={path} aria-current={pathname === path ? 'page' : undefined}><Icon /><span>{t(`tool.${id}`)}</span></Link>
                            </SidebarMenuSubButton>
                        </SidebarMenuSubItem>
                    ))}
                </SidebarMenuSub>
            )}
        </SidebarMenuItem>
    );
};
