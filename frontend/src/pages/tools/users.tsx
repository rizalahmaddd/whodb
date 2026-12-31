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

import { useLazyQuery, useMutation, useQuery } from '@apollo/client/react';
import { Alert, AlertDescription, Badge, Button, CopyButton, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, toast } from '@clidey/ux';
import type { SourceRoleChangeInput, SourceRolePlanQuery, SourceRolesQuery } from '@graphql';
import { ChangeSourceRoleDocument, SourceAccessLevel, SourceRoleAction, SourceRolePlanDocument, SourceRolesDocument } from '@graphql';
import type { FC } from 'react';
import { useState } from 'react';
import { Loading } from '@/components/loading';
import { useTranslation } from '@/hooks/use-translation';
import { errorMessage } from '@/pages/sync/sync-api';
import { ph } from '@/utils/privacy';
import { Choice, Confirmation, ConnectionPicker, DatabaseList, ErrorNote, Field, LockedNote, PlainTable } from './parts';
import { ToolPage } from './tool-page';
import { useDatabases, useToolConnections } from './tools-api';

type Role = SourceRolesQuery['SourceRoles'][number];
type Editing = { action: SourceRoleAction; role: string };

const passwordLength = 24;
const alphabet = 'ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz23456789-_';

/** Makes a password that needs no quoting anywhere. */
function generatePassword(): string {
    const letters: string[] = [];
    while (letters.length < passwordLength) {
        for (const byte of crypto.getRandomValues(new Uint8Array(passwordLength))) {
            // Leaving out the highest values keeps every character equally likely.
            if (byte < alphabet.length * 4 && letters.length < passwordLength) letters.push(alphabet[byte % alphabet.length]);
        }
    }
    return letters.join('');
}

const RoleDialog: FC<{ connectionId: string; editing: Editing; onClose: () => void; onChanged: () => void }> = ({ connectionId, editing, onClose, onChanged }) => {
    const { t } = useTranslation('pages/tools');
    const { action } = editing;
    const { databases, loading: listing, error: listError } = useDatabases(connectionId);
    const [role, setRole] = useState(editing.role);
    const [password, setPassword] = useState('');
    const [selected, setSelected] = useState<ReadonlySet<string>>(new Set());
    const [access, setAccess] = useState(SourceAccessLevel.Read);
    const [confirmation, setConfirmation] = useState('');
    const [plan, setPlan] = useState<SourceRolePlanQuery['SourceRolePlan']>();
    const [error, setError] = useState('');
    const [warnings, setWarnings] = useState<string[]>([]);
    const [fetchPlan, planning] = useLazyQuery(SourceRolePlanDocument, { fetchPolicy: 'network-only' });
    const [change, changing] = useMutation(ChangeSourceRoleDocument);

    const withPassword = action === SourceRoleAction.Create || action === SourceRoleAction.Password;
    const withDatabases = action === SourceRoleAction.Create || action === SourceRoleAction.Grant || action === SourceRoleAction.Revoke;
    const withAccess = action === SourceRoleAction.Create || action === SourceRoleAction.Grant;
    const input: SourceRoleChangeInput = {
        Action: action, Role: role.trim(),
        Password: withPassword ? password : undefined,
        Databases: withDatabases ? [...selected] : undefined,
        Access: withAccess ? access : undefined,
    };
    const ready = Boolean(role.trim()) && (!withPassword || password) && (action === SourceRoleAction.Create || !withDatabases || selected.size > 0);

    const preview = async () => {
        setError('');
        try {
            const { data, error: failure } = await fetchPlan({ variables: { connectionId, change: input } });
            if (failure) throw failure;
            setPlan(data?.SourceRolePlan);
        } catch (failure) {
            setError(errorMessage(failure));
        }
    };
    const apply = async () => {
        setError('');
        try {
            const { data } = await change({ variables: { connectionId, change: input } });
            const missed = data?.ChangeSourceRole.Warnings ?? [];
            setWarnings(missed);
            if (missed.length > 0) return;
            toast.success(t('roleChanged', { role: input.Role }));
            onClose();
        } catch (failure) {
            setError(errorMessage(failure));
        } finally {
            // A change that failed halfway keeps what was already applied.
            onChanged();
        }
    };

    if (warnings.length > 0) {
        return (
            <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
                <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl" data-testid="role-warnings">
                    <DialogHeader><DialogTitle>{t('roleChanged', { role: input.Role })}</DialogTitle><DialogDescription>{t('roleWarnings')}</DialogDescription></DialogHeader>
                    <Alert variant="warning"><AlertDescription><ul className={`max-h-80 list-disc overflow-auto pl-4 ${ph.mask}`}>{warnings.map(warning => <li key={warning} className="break-words">{warning}</li>)}</ul></AlertDescription></Alert>
                    <DialogFooter><Button onClick={onClose}>{t('close')}</Button></DialogFooter>
                </DialogContent>
            </Dialog>
        );
    }
    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="max-h-[90vh] overflow-y-auto sm:max-w-2xl" data-testid="role-dialog">
                <DialogHeader><DialogTitle>{t(`role.${action}`, { role: editing.role })}</DialogTitle><DialogDescription>{t(`roleHint.${action}`)}</DialogDescription></DialogHeader>
                <div className="flex min-w-0 flex-col gap-4">
                    {plan ? (
                        <pre className={`max-h-96 overflow-auto whitespace-pre-wrap break-words rounded-md border border-border p-3 font-mono text-xs ${ph.mask}`} data-testid="role-plan">{plan.map(statement => statement.Database ? `-- ${statement.Database}\n${statement.SQL}` : statement.SQL).join('\n\n')}</pre>
                    ) : (
                        <>
                            {action === SourceRoleAction.Create && <Field label={t('userName')}><Input value={role} onChange={(event) => { setRole(event.target.value); }} aria-label={t('userName')} autoComplete="off" data-testid="role-name" /></Field>}
                            {withPassword && (
                                <Field label={t('password')}>
                                    <div className="flex gap-2">
                                        <Input className={ph.mask} value={password} onChange={(event) => { setPassword(event.target.value); }} aria-label={t('password')} autoComplete="new-password" data-testid="role-password" />
                                        <Button variant="outline" onClick={() => { setPassword(generatePassword()); }} data-testid="role-generate">{t('generatePassword')}</Button>
                                        {password && <CopyButton text={password} variant="outline" aria-label={t('copyPassword')} />}
                                    </div>
                                    <p className="text-xs text-muted-foreground">{t('passwordHint')}</p>
                                </Field>
                            )}
                            {withAccess && <Choice label={t('access')} value={access} onChange={setAccess} testId="role-access" options={Object.values(SourceAccessLevel).map(value => ({ value, label: t(`access.${value}`), hint: t(`accessHint.${value}`) }))} />}
                            {withDatabases && <DatabaseList databases={databases} loading={listing} selected={selected} onChange={setSelected} />}
                        </>
                    )}
                    {plan && action === SourceRoleAction.Drop && <Confirmation label={t('confirmDropRole', { role: editing.role })} value={confirmation} onChange={setConfirmation} />}
                    <ErrorNote message={error || listError} />
                </div>
                <DialogFooter>
                    <Button variant="outline" onClick={plan ? () => { setPlan(undefined); } : onClose}>{plan ? t('back') : t('cancel')}</Button>
                    {plan
                        ? <Button variant={action === SourceRoleAction.Drop ? 'destructive' : 'default'} disabled={changing.loading || (action === SourceRoleAction.Drop && confirmation !== editing.role)} onClick={() => { void apply(); }} data-testid="role-apply">{t('applyChange')}</Button>
                        : <Button disabled={!ready || planning.loading} onClick={() => { void preview(); }} data-testid="role-preview">{t('previewSql')}</Button>}
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};

/** Lists the users of a server and changes what they may do. */
export const UsersPage: FC = () => {
    const { t } = useTranslation('pages/tools');
    const connections = useToolConnections();
    const [chosen, setChosen] = useState('');
    const connectionId = chosen || (connections.current?.Id ?? '');
    const { data, loading, error, refetch } = useQuery(SourceRolesDocument, { variables: { connectionId }, skip: !connectionId, fetchPolicy: 'network-only' });
    const [editing, setEditing] = useState<Editing>();
    const [search, setSearch] = useState('');
    const locked = connections.isLocked(connectionId);
    const roles = (data?.SourceRoles ?? []).filter(role => role.Name.toLowerCase().includes(search.trim().toLowerCase()));
    const flags = (role: Role) => [
        role.Superuser && t('flag.superuser'), role.CreateDatabase && t('flag.createDatabase'), role.CreateRole && t('flag.createRole'), role.Replication && t('flag.replication'), !role.Login && t('flag.noLogin'),
    ].filter(flag => flag !== false);

    return (
        <ToolPage tool="users" actions={<Button size="sm" disabled={locked || !connectionId} onClick={() => { setEditing({ action: SourceRoleAction.Create, role: '' }); }} data-testid="role-create">{t('createUser')}</Button>}>
            <ConnectionPicker connections={connections} value={connectionId} onChange={setChosen} label={t('connection')} />
            <LockedNote locked={locked} />
            <ErrorNote message={error?.message ?? ''} />
            {loading && !data && <Loading />}
            {data && (
                <>
                    <Input className="w-full sm:w-72" value={search} onChange={(event) => { setSearch(event.target.value); }} placeholder={t('searchUsers')} aria-label={t('searchUsers')} data-testid="role-search" />
                    <PlainTable testId="roles" headings={[{ key: 'name', label: t('user') }, { key: 'flags', label: t('rights') }, { key: 'member', label: t('memberOf') }, { key: 'owns', label: t('ownsDatabases') }, { key: 'until', label: t('validUntil') }, { key: 'actions', label: <span className="sr-only">{t('actions')}</span> }]}>
                        {roles.map(role => (
                            <tr key={role.Name} data-testid="role" data-role={role.Name}>
                                <td className={`break-all font-medium ${ph.mask}`}>{role.Name}{role.Current && <Badge className="ml-2" variant="outline">{t('you')}</Badge>}</td>
                                <td><div className="flex flex-wrap gap-1">{flags(role).map(flag => <Badge key={flag} variant="outline">{flag}</Badge>)}</div></td>
                                <td className="break-words">{role.MemberOf.join(', ')}</td>
                                <td className="break-words">{role.OwnsDatabases.join(', ')}</td>
                                <td>{role.ValidUntil && new Date(role.ValidUntil).toLocaleString()}</td>
                                <td>
                                    <div className="flex flex-wrap justify-end gap-2">
                                        {[SourceRoleAction.Password, SourceRoleAction.Grant, SourceRoleAction.Revoke, SourceRoleAction.Drop].map(action => (
                                            (action !== SourceRoleAction.Drop || !role.Current) && <Button key={action} size="sm" variant="outline" disabled={locked} onClick={() => { setEditing({ action, role: role.Name }); }} data-testid={`role-${action}`}>{t(`roleAction.${action}`)}</Button>
                                        ))}
                                    </div>
                                </td>
                            </tr>
                        ))}
                    </PlainTable>
                </>
            )}
            {editing && <RoleDialog connectionId={connectionId} editing={editing} onClose={() => { setEditing(undefined); }} onChanged={() => { void refetch(); }} />}
        </ToolPage>
    );
};
