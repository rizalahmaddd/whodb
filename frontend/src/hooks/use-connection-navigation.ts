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

import { useCallback } from 'react';
import { useLocation, useNavigate } from 'react-router-dom';
import { InternalRoutes } from '@/config/routes';
import { useAppDispatch, useAppSelector } from '@/store/hooks';
import { DatabaseActions } from '@/store/database';
import { useProfileSwitch } from '@/hooks/use-profile-switch';

/** Moves this tab to another connection, database or schema and to a page that shows it. */
export const useConnectionNavigation = (errorMessage: string) => {
    const dispatch = useAppDispatch();
    const navigate = useNavigate();
    const pathname = useLocation().pathname;
    const current = useAppSelector(state => state.auth.current);
    const profiles = useAppSelector(state => state.auth.profiles);
    const { switchProfile, loading } = useProfileSwitch({ errorMessage });

    const changeConnection = useCallback(async (id: string, database?: string) => {
        const profile = profiles.find(candidate => candidate.Id === id);
        if (profile) await switchProfile(profile, database);
    }, [profiles, switchProfile]);

    const changeDatabase = useCallback((database: string) => {
        if (database === '' || !current?.Id) return;
        if (pathname !== InternalRoutes.Graph.path && pathname !== InternalRoutes.Dashboard.StorageUnit.path) {
            void navigate(InternalRoutes.Dashboard.StorageUnit.path);
        }
        void changeConnection(current.Id, database);
    }, [changeConnection, current, navigate, pathname]);

    const changeSchema = useCallback((schema: string) => {
        if (schema === '') return;
        if (pathname === InternalRoutes.Dashboard.StorageUnit.path) {
            void navigate(InternalRoutes.Dashboard.StorageUnit.path, { replace: true, state: {} });
        } else if (pathname !== InternalRoutes.Graph.path) {
            void navigate(InternalRoutes.Dashboard.StorageUnit.path);
        }
        dispatch(DatabaseActions.setSchema(schema));
    }, [dispatch, navigate, pathname]);

    return { changeConnection, changeDatabase, changeSchema, switchProfile, loading };
};
