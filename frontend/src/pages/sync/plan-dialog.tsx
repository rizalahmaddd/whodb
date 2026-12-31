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

import { useMutation } from '@apollo/client/react';
import { Alert, AlertDescription, Badge, Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, IconDownload, Input, Label } from '@clidey/ux';
import type { SourceSyncPlanQuery, SourceSyncRequestInput } from '@graphql';
import { StartSourceSyncDocument } from '@graphql';
import type { FC } from 'react';
import { useMemo, useState } from 'react';
import { useTranslation } from '@/hooks/use-translation';
import type { SyncSides } from './sync-api';
import { downloadText, errorMessage } from './sync-api';

/** A structure plan as the API returns it. */
export type SyncPlan = SourceSyncPlanQuery['SourceSyncPlan'];

/** Props for the plan preview. */
export type PlanDialogProps = {
    plan: SyncPlan;
    sides: SyncSides;
    targetLocked: boolean;
    /** What else the job does besides running the plan. */
    request?: Pick<SourceSyncRequestInput, 'Tables' | 'Write'>;
    /** Adds objects to the selection and plans again. */
    onAddItems?: (items: string[]) => void;
    onClose: () => void;
    onStarted: (jobId: string) => void;
};

/** Shows the SQL of a structure sync and runs it once confirmed. */
export const PlanDialog: FC<PlanDialogProps> = ({ plan, sides, targetLocked, request, onAddItems, onClose, onStarted }) => {
    const { t } = useTranslation('pages/sync');
    const [startSync, { loading }] = useMutation(StartSourceSyncDocument);
    const [confirmation, setConfirmation] = useState('');
    const [error, setError] = useState('');
    const destructive = plan.Statements.filter(statement => statement.Destructive).length;
    const separate = plan.Statements.some(statement => statement.OutsideTransaction);
    const copiesData = Boolean(request?.Tables);
    const confirmed = destructive === 0 || confirmation === sides.to.Database;

    const skipped = useMemo(() => {
        const causes = new Map<string, { reason: string; items: string[] }>();
        for (const item of plan.Skipped) {
            const cause = causes.get(item.Cause) ?? { reason: item.Reason, items: [] };
            if (item.Id !== item.Cause) cause.items.push(item.Id);
            causes.set(item.Cause, cause);
        }
        return [...causes];
    }, [plan.Skipped]);

    const run = async () => {
        setError('');
        try {
            const { data } = await startSync({ variables: { ...sides, confirmation, request: { ...request, Items: plan.Items, PlanHash: plan.Hash } } });
            if (data) onStarted(data.StartSourceSync.Id);
        } catch (startError) {
            setError(errorMessage(startError));
        }
    };

    return (
        <Dialog open onOpenChange={(open) => { if (!open) onClose(); }}>
            <DialogContent className="flex max-h-[85vh] flex-col sm:max-w-3xl" data-testid="sync-plan">
                <DialogHeader>
                    <DialogTitle>{t('planTitle')}</DialogTitle>
                    <DialogDescription>
                        {plan.Statements.length === 0 ? t('planEmpty') : t('planDescription', { count: plan.Statements.length, database: sides.to.Database })}
                    </DialogDescription>
                </DialogHeader>
                <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto">
                    {skipped.length > 0 && (
                        <Alert variant="warning" data-testid="sync-plan-skipped">
                            <AlertDescription>
                                <p>{t('planSkipped', { count: plan.Skipped.length })}</p>
                                <ul className="mt-2 flex max-h-60 flex-col gap-2 overflow-y-auto">
                                    {skipped.map(([cause, { reason, items }]) => (
                                        <li key={cause}>
                                            <p className="break-all font-medium">{cause}</p>
                                            <p>{t(`manual.${reason}`)}</p>
                                            {items.length > 0 && <p className="break-all">{t('planSkippedNeededBy', { items: items.join(', ') })}</p>}
                                        </li>
                                    ))}
                                </ul>
                            </AlertDescription>
                        </Alert>
                    )}
                    {plan.Added.length > 0 && (
                        <Alert variant="info"><AlertDescription>{t('planAdded', { items: plan.Added.join(', ') })}</AlertDescription></Alert>
                    )}
                    {plan.Mentioned.length > 0 && (
                        <Alert variant="warning">
                            <AlertDescription>
                                <p>{t('planMentioned', { items: plan.Mentioned.join(', ') })}</p>
                                {onAddItems && (
                                    <Button size="sm" variant="outline" className="mt-2" onClick={() => { onAddItems(plan.Mentioned); }} data-testid="sync-plan-add-mentioned">
                                        {t('planAddMentioned')}
                                    </Button>
                                )}
                            </AlertDescription>
                        </Alert>
                    )}
                    {separate && <Alert variant="info"><AlertDescription>{t('planSeparate')}</AlertDescription></Alert>}
                    <ol className="flex flex-col gap-2" data-testid="sync-plan-statements">
                        {plan.Statements.map(statement => (
                            <li key={statement.SQL} className="rounded-md border border-border p-3">
                                {(statement.Destructive || statement.OutsideTransaction || (statement.AfterData && copiesData)) && (
                                    <div className="mb-2 flex flex-wrap gap-1">
                                        {statement.Destructive && <Badge variant="destructive">{t('destructive')}</Badge>}
                                        {statement.OutsideTransaction && <Badge variant="outline">{t('outsideTransaction')}</Badge>}
                                        {statement.AfterData && copiesData && <Badge variant="outline">{t('afterData')}</Badge>}
                                    </div>
                                )}
                                <pre className="whitespace-pre-wrap break-words font-mono text-xs">{statement.SQL};</pre>
                            </li>
                        ))}
                    </ol>
                </div>
                {destructive > 0 && (
                    <div className="flex flex-col gap-2">
                        <Label htmlFor="sync-plan-confirmation">{t('confirmDrops', { count: destructive, database: sides.to.Database })}</Label>
                        <Input id="sync-plan-confirmation" value={confirmation} onChange={(event) => { setConfirmation(event.target.value); }} autoComplete="off" data-testid="sync-plan-confirmation" />
                    </div>
                )}
                {targetLocked && <Alert variant="warning"><AlertDescription>{t('targetLocked')}</AlertDescription></Alert>}
                {error && <Alert variant="destructive"><AlertDescription>{error}</AlertDescription></Alert>}
                <DialogFooter>
                    <Button
                        variant="outline"
                        disabled={plan.Statements.length === 0}
                        onClick={() => { downloadText(`${sides.to.Database}-sync.sql`, plan.Statements.map(statement => `${statement.SQL};\n`).join('\n')); }}
                    >
                        <IconDownload className="size-4" />{t('downloadSql')}
                    </Button>
                    <Button variant="outline" onClick={onClose}>{t('cancel')}</Button>
                    <Button
                        variant={destructive > 0 ? 'destructive' : 'default'}
                        disabled={loading || targetLocked || !confirmed || (plan.Statements.length === 0 && !request?.Tables?.length)}
                        onClick={() => { void run(); }}
                        data-testid="sync-plan-run"
                    >
                        {t('runOn', { database: sides.to.Database })}
                    </Button>
                </DialogFooter>
            </DialogContent>
        </Dialog>
    );
};
