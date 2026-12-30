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

import { Button, cn, Input, Popover, PopoverContent, PopoverTrigger } from '@clidey/ux';
import type { ComponentProps, FC } from 'react';
import { useState } from 'react';
import { WhoDBChatIcon } from './whodb-chat-icon';
import { useTranslation } from '@/hooks/use-translation';
import { useAppSelector } from '@/store/hooks';
import type { DateTimeParts, TemporalKind } from '@/utils/date-time-value';
import { currentDateTime, formatDateTime, getTemporalKind, monthDays, parseDateTime, today } from '@/utils/date-time-value';

const booleanTypes = new Set(['BOOLEAN', 'BOOL']);
const booleanValues = ['true', 'false'];

type PickerProps = { value: string; onPick: (value: string, done: boolean) => void };

const DateTimePicker: FC<PickerProps & { kind: TemporalKind; withZone: boolean }> = ({ kind, withZone, value, onPick }) => {
    const { t } = useTranslation('components/typed-value-input');
    const locale = useAppSelector(state => state.settings.language).replace('_', '-');
    const parts: DateTimeParts = parseDateTime(value) ?? { date: '', time: '', separator: ' ', suffix: '' };
    const [month, setMonth] = useState(() => (parts.date || today()).slice(0, 7));
    const [year, index] = [Number(month.slice(0, 4)), Number(month.slice(5)) - 1];
    const days = monthDays(year, index);
    const name = (options: Intl.DateTimeFormatOptions, day: string) => new Date(`${day}T00:00:00Z`).toLocaleDateString(locale, { ...options, timeZone: 'UTC' });
    const move = (by: number) => { setMonth(new Date(Date.UTC(year, index + by, 1)).toISOString().slice(0, 7)); };

    return (
        <div className="flex flex-col gap-3" data-testid="date-time-picker">
            {kind !== 'time' && (
                <div>
                    <div className="mb-2 flex items-center justify-between">
                        <Button type="button" variant="ghost" size="icon" onClick={() => { move(-1); }} aria-label={t('previousMonth')}><WhoDBChatIcon name="chevron-left" /></Button>
                        <span className="text-sm font-medium" aria-live="polite">{name({ month: 'long', year: 'numeric' }, `${month}-01`)}</span>
                        <Button type="button" variant="ghost" size="icon" onClick={() => { move(1); }} aria-label={t('nextMonth')}><WhoDBChatIcon name="chevron-right" /></Button>
                    </div>
                    <div className="grid grid-cols-7 gap-0.5 text-center">
                        {days.slice(0, 7).map(day => <span key={day} className="py-1 text-xs text-muted-foreground">{name({ weekday: 'short' }, day)}</span>)}
                        {days.map(day => (
                            <Button
                                key={day}
                                type="button"
                                size="icon"
                                variant={day === parts.date ? 'default' : 'ghost'}
                                className={cn('size-8 text-sm font-normal', !day.startsWith(month) && 'opacity-40', day === today() && day !== parts.date && 'ring-1 ring-border')}
                                aria-label={name({ dateStyle: 'full' }, day)}
                                aria-pressed={day === parts.date}
                                data-date={day}
                                onClick={() => { onPick(formatDateTime(kind, { ...parts, date: day }), kind === 'date'); }}
                            >
                                {Number(day.slice(8))}
                            </Button>
                        ))}
                    </div>
                </div>
            )}
            <div className="flex items-center gap-2">
                {kind !== 'date' && (
                    <Input
                        type="time"
                        step={1}
                        className="flex-1 dark:[color-scheme:dark]"
                        value={parts.time}
                        onChange={(event) => { if (event.target.value) onPick(formatDateTime(kind, { ...parts, date: parts.date || today(), time: event.target.value }), false); }}
                        aria-label={t('time')}
                        data-testid="picker-time"
                    />
                )}
                <Button type="button" variant="secondary" size="sm" className={cn(kind === 'date' && 'w-full')} onClick={() => { onPick(currentDateTime(kind, withZone), true); }} data-testid="picker-now">
                    {kind === 'date' ? t('today') : t('now')}
                </Button>
            </div>
        </div>
    );
};

const OptionPicker: FC<PickerProps & { options: string[] }> = ({ options, value, onPick }) => (
    <div className="flex max-h-64 flex-col overflow-y-auto" data-testid="option-picker">
        {options.map(option => (
            <Button key={option} type="button" size="sm" variant={option === value ? 'secondary' : 'ghost'} className="shrink-0 justify-start font-normal" aria-pressed={option === value} onClick={() => { onPick(option, true); }}>
                {option}
            </Button>
        ))}
    </div>
);

/** Props for a value editor. The rest goes to the text input. */
export type TypedValueInputProps = Omit<ComponentProps<typeof Input>, 'onChange' | 'value'> & {
    value: string;
    onValueChange: (value: string) => void;
    /** The column type, with or without a length. */
    columnType?: string;
    /** The only values the column accepts, if it has such a list. */
    options?: string[];
};

/** A text input with a picker next to it when the column type has one. */
export const TypedValueInput: FC<TypedValueInputProps> = ({ value, onValueChange, columnType = '', options, ...props }) => {
    const { t } = useTranslation('components/typed-value-input');
    const [open, setOpen] = useState(false);
    const type = columnType.replace(/\(.*?\)/, '').trim().toUpperCase();
    const kind = getTemporalKind(type);
    const choices = options?.length ? options : booleanTypes.has(type) ? booleanValues : undefined;
    const input = <Input {...props} value={value} onChange={(event) => { onValueChange(event.target.value); }} />;
    if (props.disabled || (!kind && !choices)) return input;

    const pick = (picked: string, done: boolean) => {
        onValueChange(picked);
        if (done) setOpen(false);
    };
    return (
        <div className="relative [&_[data-slot=input]]:pr-10">
            {input}
            <Popover open={open} onOpenChange={setOpen}>
                <PopoverTrigger>
                    <Button type="button" variant="ghost" size="icon" className="absolute right-1 top-1/2 size-7 -translate-y-1/2" aria-label={choices ? t('chooseValue') : kind === 'time' ? t('chooseTime') : t('chooseDate')} data-testid="value-picker">
                        <WhoDBChatIcon name={choices ? 'chevron-down' : kind === 'time' ? 'clock' : 'calendar'} />
                    </Button>
                </PopoverTrigger>
                <PopoverContent align="end" className={choices ? 'w-52 p-1' : 'w-auto p-3'}>
                    {choices
                        ? <OptionPicker options={choices} value={value} onPick={pick} />
                        : kind && <DateTimePicker kind={kind} withZone={type.endsWith('TZ') || type.includes('WITH TIME ZONE')} value={value} onPick={pick} />}
                </PopoverContent>
            </Popover>
        </div>
    );
};
