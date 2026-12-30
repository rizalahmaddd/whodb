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

/** The parts of a date or time value as the database writes them. */
export type DateTimeParts = {
    date: string;
    time: string;
    /** What stands between the date and the time. */
    separator: string;
    /** Fractions of a second and the time zone. They are kept as they are. */
    suffix: string;
};

/** Which picker fits a column type. */
export type TemporalKind = 'date' | 'time' | 'timestamp';

const kinds: Record<string, TemporalKind> = {
    DATE: 'date', DATE32: 'date',
    TIME: 'time', TIMETZ: 'time', 'TIME WITH TIME ZONE': 'time', 'TIME WITHOUT TIME ZONE': 'time',
    DATETIME: 'timestamp', DATETIME2: 'timestamp', SMALLDATETIME: 'timestamp', DATETIME64: 'timestamp',
    TIMESTAMP: 'timestamp', TIMESTAMPTZ: 'timestamp', 'TIMESTAMP WITH TIME ZONE': 'timestamp', 'TIMESTAMP WITHOUT TIME ZONE': 'timestamp',
};

/** Returns the picker for a column type without its length, if it holds dates or times. */
export function getTemporalKind(type: string): TemporalKind | undefined {
    return kinds[type.toUpperCase()];
}

const pattern = /^(?:(\d{4}-\d{2}-\d{2})(?:([T ])(\d{2}:\d{2}(?::\d{2})?)(.*))?|(\d{2}:\d{2}(?::\d{2})?)(.*))$/;

/** Splits a value into its parts, or returns undefined for anything a picker cannot show. */
export function parseDateTime(value: string): DateTimeParts | undefined {
    const match = pattern.exec(value.trim());
    if (!match) return undefined;
    return { date: match[1] ?? '', separator: match[2] ?? ' ', time: match[3] ?? match[5] ?? '', suffix: match[4] ?? match[6] ?? '' };
}

/** Writes the parts back in the form the column type needs. */
export function formatDateTime(kind: TemporalKind, { date, time, separator, suffix }: DateTimeParts): string {
    if (kind === 'date') return date;
    const clock = `${time || '00:00:00'}${suffix}`;
    return kind === 'time' ? clock : `${date}${separator}${clock}`;
}

const two = (value: number) => String(value).padStart(2, '0');

/** Returns today's date on the user's clock. */
export function today(now = new Date()): string {
    return `${now.getFullYear()}-${two(now.getMonth() + 1)}-${two(now.getDate())}`;
}

/** Returns the current moment: in UTC for types with a time zone, on the user's clock otherwise. */
export function currentDateTime(kind: TemporalKind, withZone: boolean, now = new Date()): string {
    if (withZone) {
        const [date, clock] = now.toISOString().split('T');
        return formatDateTime(kind, { date, time: clock.slice(0, 8), separator: 'T', suffix: 'Z' });
    }
    return formatDateTime(kind, { date: today(now), time: `${two(now.getHours())}:${two(now.getMinutes())}:${two(now.getSeconds())}`, separator: ' ', suffix: '' });
}

/** Returns the days of a month in weeks that start on Monday, padded with neighboring days. */
export function monthDays(year: number, month: number): string[] {
    const first = new Date(Date.UTC(year, month, 1));
    const offset = (first.getUTCDay() + 6) % 7;
    const count = Math.ceil((offset + new Date(Date.UTC(year, month + 1, 0)).getUTCDate()) / 7) * 7;
    return Array.from({ length: count }, (_, index) => new Date(Date.UTC(year, month, 1 - offset + index)).toISOString().slice(0, 10));
}
