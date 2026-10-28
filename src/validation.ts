// Parsing and validation of user-supplied path parameters

import { BadRequestError } from './errors.ts';
import { toIrishRailDate } from './parser.ts';
import type { ServiceType } from './types.ts';

const SERVICE_TYPES: Record<string, ServiceType> = {
    all: 'A', a: 'A',
    main: 'M', mainline: 'M', m: 'M',
    suburban: 'S', sub: 'S', s: 'S',
    dart: 'D', d: 'D',
};

export const SERVICE_TYPE_NAMES: Record<Exclude<ServiceType, 'A'>, string> = {
    M: 'Mainline',
    S: 'Suburban',
    D: 'DART',
};

export function parseServiceType(value: string | undefined): ServiceType {
    const type = SERVICE_TYPES[(value ?? 'all').toLowerCase()];
    if (!type) {
        throw new BadRequestError(`Invalid type '${value}', expected one of: all, mainline, suburban, dart`);
    }
    return type;
}

// The upstream API looks between 1 and 90 minutes ahead
export function parseMinutes(value: string | undefined): number {
    if (value === undefined) {
        return 90;
    }

    const minutes = Number(value);
    if (!/^\d+$/.test(value) || minutes < 1 || minutes > 90) {
        throw new BadRequestError('Time must be a whole number of minutes between 1 and 90');
    }
    return minutes;
}

export function parseTrainId(value: string): string {
    const id = value.trim().toUpperCase();
    if (!/^[A-Z0-9]{1,8}$/.test(id)) {
        throw new BadRequestError(`Invalid train ID '${value}'`);
    }
    return id;
}

// Accepts DD-MM-YYYY or YYYY-MM-DD and returns the upstream "DD Mon YYYY" format
export function parseHistoryDate(value: string): string {
    let match = /^(\d{2})-(\d{2})-(\d{4})$/.exec(value);
    let [day, month, year] = match ? [match[1], match[2], match[3]] : [];

    if (!match) {
        match = /^(\d{4})-(\d{2})-(\d{2})$/.exec(value);
        [year, month, day] = match ? [match[1], match[2], match[3]] : [];
    }

    const date = new Date(`${year}-${month}-${day}T00:00:00Z`);
    if (!match || Number.isNaN(date.getTime()) || date.getUTCDate() !== Number(day)) {
        throw new BadRequestError(`Invalid date '${value}', expected DD-MM-YYYY`);
    }

    return toIrishRailDate(`${year}-${month}-${day}`);
}

// 'all'/'a' includes timing points, 'stops'/'s' leaves them out
export function parseIncludeTimingPoints(value: string | undefined): boolean {
    switch ((value ?? 'all').toLowerCase()) {
        case 'all':
        case 'a':
            return true;
        case 'stops':
        case 's':
            return false;
        default:
            throw new BadRequestError(`Invalid history type '${value}', expected 'all' or 'stops'`);
    }
}
