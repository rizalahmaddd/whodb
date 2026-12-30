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

import { useMutation } from "@apollo/client/react";
import { Button, Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, Input, toast } from "@clidey/ux";
import { RenameSourceConnectionDocument } from "@graphql";
import type { FC, FormEvent } from "react";
import { useEffect, useState } from "react";
import { useTranslation } from "@/hooks/use-translation";
import { AuthActions, type LocalLoginProfile } from "@/store/auth";
import { useAppDispatch } from "@/store/hooks";
import { ph } from "@/utils/privacy";

/** Props for the rename profile dialog. */
export type RenameProfileDialogProps = {
    open: boolean;
    onOpenChange: (open: boolean) => void;
    profile: LocalLoginProfile;
};

/** Dialog that names a connection of the browser session. */
export const RenameProfileDialog: FC<RenameProfileDialogProps> = ({ open, onOpenChange, profile }) => {
    const { t } = useTranslation("components/sidebar");
    const dispatch = useAppDispatch();
    const [renameConnection, { loading }] = useMutation(RenameSourceConnectionDocument);
    const [name, setName] = useState("");

    useEffect(() => {
        if (open) {
            setName(profile.Name ?? "");
        }
    }, [open, profile.Name]);

    const handleSubmit = async (event: FormEvent) => {
        event.preventDefault();
        const trimmed = name.trim();
        try {
            await renameConnection({ variables: { id: profile.Id, name: trimmed } });
            dispatch(AuthActions.rename({ id: profile.Id, name: trimmed }));
            onOpenChange(false);
        } catch (error) {
            toast.error(t("renameFailed", { error: error instanceof Error ? error.message : String(error) }));
        }
    };

    return (
        <Dialog open={open} onOpenChange={onOpenChange}>
            <DialogContent className="max-w-sm">
                <form className="flex flex-col gap-4" onSubmit={(event) => { void handleSubmit(event); }}>
                    <DialogHeader>
                        <DialogTitle>{t("renameProfile")}</DialogTitle>
                        <DialogDescription>{t("renameProfileDescription")}</DialogDescription>
                    </DialogHeader>
                    <Input
                        autoFocus
                        className={ph.mask}
                        value={name}
                        maxLength={100}
                        onChange={(event) => { setName(event.target.value); }}
                        aria-label={t("profileName")}
                        data-testid="rename-profile-input"
                    />
                    <DialogFooter>
                        <Button type="button" variant="outline" onClick={() => { onOpenChange(false); }}>{t("cancel")}</Button>
                        <Button type="submit" disabled={loading} data-testid="rename-profile-save">{t("save")}</Button>
                    </DialogFooter>
                </form>
            </DialogContent>
        </Dialog>
    );
};
