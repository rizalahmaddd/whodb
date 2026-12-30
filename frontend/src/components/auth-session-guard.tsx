/*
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

import { LoadingPage } from './loading';
import type { FC, ReactNode } from 'react';
import { Fragment, useEffect, useState } from 'react';
import { Navigate } from 'react-router-dom';
import { AuthActions } from '../store/auth';
import { useAppDispatch, useAppSelector } from '../store/hooks';
import { isDesktopApp } from '../utils/external-links';
import { loadSessionProfiles } from '../utils/session-connections';
import { readLastUsedConnection, readTabConnection } from '../utils/tab-connection';

interface AuthSessionGuardProps {
  children: ReactNode;
}

/**
 * Restores CE UI auth state from the backend-owned browser session.
 *
 * Checks the session at most once, on mount, deliberately excluding
 * `loggedIn` from the effect's dependency array: this component wraps
 * `PrivateRoute`'s `<Outlet/>` and stays mounted across in-app navigation
 * *and* across login/logout, so a `loggedIn`-reactive effect would re-fire
 * on every `AuthActions.login()`/`logout()` dispatch — racing with (and
 * clobbering) in-flight profile/database switches, and re-showing the
 * loading view mid-navigation on `/logout` right as it navigates to
 * `/login` (observed as Playwright `net::ERR_ABORTED` on that navigation).
 * Once the mount check completes, redirect/render decisions read `loggedIn`
 * directly so they still reflect logins/logouts dispatched elsewhere — this
 * component just never re-fetches the session to do so. Session expiry
 * mid-session is already handled separately by the GraphQL error link's
 * unauthenticated-response auto-login.
 *
 * The mount check itself is skipped when Redux already reports a logged-in
 * profile — this component first mounts right after the login page's own
 * `AuthActions.login()` dispatch.
 *
 * After any login, the profile list is read back from the session, which is
 * what marks a profile as connected and lets the switcher skip a new login.
 *
 * Children are keyed by connection and database: two Postgres servers produce
 * identical query variables, so without a remount `useQuery` would keep showing
 * the previous server's data after a switch.
 */
export const AuthSessionGuard: FC<AuthSessionGuardProps> = ({ children }) => {
  const dispatch = useAppDispatch();
  const loggedIn = useAppSelector(state => state.auth.status === 'logged-in');
  const current = useAppSelector(state => state.auth.current);
  const desktopApp = isDesktopApp();
  const [checking, setChecking] = useState(true);

  useEffect(() => {
    if (desktopApp || loggedIn) {
      setChecking(false);
      return;
    }

    let mounted = true;
    const lastUsedId = readLastUsedConnection().id;
    void loadSessionProfiles().then(profiles => {
      if (!mounted) {
        return;
      }
      const connected = profiles.filter(profile => profile.Connected);
      const tab = readTabConnection();
      const restored = connected.find(profile => profile.Id === tab?.id);
      const selected = restored
        ?? connected.find(profile => profile.Id === lastUsedId)
        ?? connected.at(-1);
      if (!selected) {
        dispatch(AuthActions.logout());
        setChecking(false);
        return;
      }

      dispatch(AuthActions.login(selected));
      dispatch(AuthActions.setConnections(profiles));
      if (restored && tab && tab.database !== restored.Database) {
        dispatch(AuthActions.setLoginProfileDatabase({ id: restored.Id, database: tab.database }));
      }
      setChecking(false);
    }).catch(() => {
      if (!mounted) {
        return;
      }
      dispatch(AuthActions.logout());
      setChecking(false);
    });

    return () => {
      mounted = false;
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps -- intentionally excludes `loggedIn`; see comment above
  }, [desktopApp, dispatch]);

  const needsConnections = !desktopApp && current != null && current.Connected == null;
  useEffect(() => {
    if (!needsConnections) {
      return;
    }
    loadSessionProfiles()
      .then(profiles => { dispatch(AuthActions.setConnections(profiles)); })
      .catch((error: unknown) => { console.error('Failed to load session connections:', error); });
  }, [current?.Id, dispatch, needsConnections]);

  if (checking) {
    return (
      <div className="min-h-screen flex items-center justify-center bg-background">
        <LoadingPage />
      </div>
    );
  }

  if (!loggedIn) {
    return <Navigate to="/login" replace />;
  }

  return <Fragment key={JSON.stringify([current?.Id, current?.Database])}>{children}</Fragment>;
};
