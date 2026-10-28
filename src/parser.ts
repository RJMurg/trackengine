// Pure functions turning Irish Rail XML into TrackEngine JSON. Nothing in here
// throws on odd upstream data: unparseable fields come back as null instead.

import { XMLParser } from 'fast-xml-parser';
import type {
    LocationType,
    Route,
    Station,
    StationBoard,
    StationSearchResult,
    StationTrain,
    StopType,
    Train,
    TrainStatus,
    TrainStop,
} from './types.ts';

type RawRecord = Record<string, unknown>;

// Repeated elements that must always come back as arrays, even when the
// response holds exactly one (or zero) of them
const LIST_ELEMENTS = new Set([
    'objStation',
    'objStationFilter',
    'objTrainPositions',
    'objStationData',
    'objTrainMovements',
]);

const xmlParser = new XMLParser({
    ignoreAttributes: true,
    ignoreDeclaration: true,
    parseTagValue: false,
    trimValues: true,
    isArray: (name) => LIST_ELEMENTS.has(name),
});

function parseList(xml: string, root: string, item: string): RawRecord[] {
    const doc = xmlParser.parse(xml) as RawRecord;
    const container = doc[root];

    // An empty response is a self-closing root element, parsed as ''
    if (container == null || typeof container !== 'object') {
        return [];
    }

    const items = (container as RawRecord)[item];
    return Array.isArray(items) ? (items as RawRecord[]) : [];
}

function text(record: RawRecord, key: string): string {
    const value = record[key];
    return typeof value === 'string' ? value.trim() : '';
}

function optionalText(record: RawRecord, key: string): string | null {
    return text(record, key) || null;
}

function toNumber(value: string): number {
    const parsed = Number(value);
    return value !== '' && Number.isFinite(parsed) ? parsed : 0;
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

// "28 Oct 2026" -> "2026-10-28"
export function toIsoDate(irishRailDate: string): string | null {
    const match = /^(\d{1,2}) ([A-Za-z]{3}) (\d{4})$/.exec(irishRailDate.trim());
    if (!match) {
        return null;
    }

    const [, day, month, year] = match as unknown as [string, string, string, string];
    const monthIndex = MONTHS.findIndex((m) => m.toLowerCase() === month.toLowerCase());
    if (monthIndex === -1) {
        return null;
    }

    return `${year}-${String(monthIndex + 1).padStart(2, '0')}-${day.padStart(2, '0')}`;
}

// "2026-10-28" -> "28 Oct 2026"
export function toIrishRailDate(isoDate: string): string {
    const [year, month, day] = isoDate.split('-').map(Number) as [number, number, number];
    return `${String(day).padStart(2, '0')} ${MONTHS[month - 1]} ${year}`;
}

function locationTypeName(code: string): LocationType {
    switch (code) {
        case 'O': return 'Origin';
        case 'D': return 'Destination';
        case 'S': return 'Stop';
        case 'T': return 'Timing Point';
        default: return code;
    }
}

// STATIONS

export function parseStations(xml: string): Station[] {
    return parseList(xml, 'ArrayOfObjStation', 'objStation').map((station) => ({
        name: text(station, 'StationDesc'),
        code: text(station, 'StationCode'),
        id: toNumber(text(station, 'StationId')),
        alias: optionalText(station, 'StationAlias'),
        latitude: toNumber(text(station, 'StationLatitude')),
        longitude: toNumber(text(station, 'StationLongitude')),
    }));
}

// The station list contains a few stations several times under different codes
// (e.g. Adamstown is ADMTN, ADAMF and ADAMS). Keep the lowest ID, which is the
// code the upstream API itself reports for the station.
export function dedupeStations(stations: Station[]): Station[] {
    const byName = new Map<string, Station>();

    for (const station of stations) {
        const existing = byName.get(station.name);
        if (!existing || station.id < existing.id) {
            byName.set(station.name, station);
        }
    }

    return [...byName.values()];
}

export function parseStationsFilter(xml: string): StationSearchResult[] {
    return parseList(xml, 'ArrayOfObjStationFilter', 'objStationFilter').map((station) => ({
        stationName: text(station, 'StationDesc').replace(/&nbsp;/g, ' '),
        stationCode: text(station, 'StationCode'),
    }));
}

// TRAINS

const STATUS_NAMES: Record<string, TrainStatus> = {
    N: 'Not running',
    R: 'Running',
    T: 'Terminated',
};

// "11:05 - Dundalk to Dublin Connolly (0 mins late)"; the space before the
// bracket is missing on terminated trains
const JOURNEY = /^(\d{1,2}:\d{2}) - (.+?) to (.+?)\s*\((-?\d+) mins? late\)$/;
const NOT_RUNNING_ROUTE = /^(.+?) to (.+)$/;
const EXPECTED_DEPARTURE = /^Expected Departure (\d{1,2}:\d{2})$/;
const TERMINATED = /^TERMINATED .+ at (\d{1,2}:\d{2})$/;

// The public message has three lines separated by a literal "\n":
//   Running:     "P709\n11:05 - Dundalk to Dublin Connolly (0 mins late)\nDeparted Dundalk next stop Drogheda"
//   Not running: "A213\nCork to Dublin Heuston\nExpected Departure 11:25"
//   Terminated:  "E260\n10:33 - Dublin Connolly to Bray(8 mins late)\nTERMINATED Bray at 11:25"
export function parsePublicMessage(status: TrainStatus, lines: string[]): Pick<Train, 'origin' | 'destination' | 'originTime' | 'destinationTime' | 'late' | 'currentMessage'> {
    const journeyLine = lines[1] ?? '';
    const statusLine = lines[2] ?? '';

    if (status === 'Not running') {
        const route = NOT_RUNNING_ROUTE.exec(journeyLine);
        return {
            origin: route?.[1] ?? null,
            destination: route?.[2] ?? null,
            originTime: EXPECTED_DEPARTURE.exec(statusLine)?.[1] ?? null,
        };
    }

    const journey = JOURNEY.exec(journeyLine);
    const result: ReturnType<typeof parsePublicMessage> = {
        origin: journey?.[2] ?? null,
        destination: journey?.[3] ?? null,
        originTime: journey?.[1] ?? null,
    };

    if (journey?.[4] !== undefined) {
        result.late = Number(journey[4]);
    }

    if (status === 'Terminated') {
        const terminated = TERMINATED.exec(statusLine);
        if (terminated?.[1]) {
            result.destinationTime = terminated[1];
        }
    }
    else if (statusLine) {
        result.currentMessage = statusLine;
    }

    return result;
}

export function parseTrains(xml: string): Train[] {
    return parseList(xml, 'ArrayOfObjTrainPositions', 'objTrainPositions').map((train) => {
        const statusCode = text(train, 'TrainStatus');
        const currentStatus = STATUS_NAMES[statusCode] ?? statusCode;
        const lines = text(train, 'PublicMessage').split('\\n').map((line) => line.trim());

        return {
            trainCode: text(train, 'TrainCode'),
            trainDate: toIsoDate(text(train, 'TrainDate')),
            direction: text(train, 'Direction'),
            currentStatus,
            ...parsePublicMessage(currentStatus, lines),
            latitude: toNumber(text(train, 'TrainLatitude')),
            longitude: toNumber(text(train, 'TrainLongitude')),
            publicMessage: lines.join('\n'),
        };
    });
}

// Groups the current trains into unique origin/destination/direction routes
export function summariseRoutes(trains: Train[]): Route[] {
    const routes = new Map<string, Route>();

    for (const train of trains) {
        const key = [train.origin, train.destination, train.direction].join('|');
        const route = routes.get(key);

        if (route) {
            route.amount++;
        }
        else {
            routes.set(key, { origin: train.origin, destination: train.destination, direction: train.direction, amount: 1 });
        }
    }

    return [...routes.values()];
}

// STATION BOARDS

// Returns null when the station has no trains in the requested window
export function parseStationBoard(xml: string): StationBoard | null {
    const rows = parseList(xml, 'ArrayOfObjStationData', 'objStationData');
    const first = rows[0];

    if (!first) {
        return null;
    }

    const trains = rows.map((row): StationTrain => {
        const locationType = locationTypeName(text(row, 'Locationtype'));
        const train: StationTrain = {
            trainCode: text(row, 'Traincode'),
            trainDate: toIsoDate(text(row, 'Traindate')),
            origin: text(row, 'Origin'),
            destination: text(row, 'Destination'),
            originTime: text(row, 'Origintime'),
            destinationTime: text(row, 'Destinationtime'),
            status: text(row, 'Status'),
            lastLocation: optionalText(row, 'Lastlocation'),
            dueIn: toNumber(text(row, 'Duein')),
            late: toNumber(text(row, 'Late')),
            direction: text(row, 'Direction'),
            trainType: text(row, 'Traintype'),
            locationType,
        };

        // Trains don't arrive at their origin or depart from their destination
        if (locationType !== 'Origin') {
            train.expectedArrival = text(row, 'Exparrival');
            train.scheduledArrival = text(row, 'Scharrival');
        }
        if (locationType !== 'Destination') {
            train.expectedDeparture = text(row, 'Expdepart');
            train.scheduledDeparture = text(row, 'Schdepart');
        }

        return train;
    });

    return {
        stationName: text(first, 'Stationfullname'),
        stationCode: text(first, 'Stationcode'),
        trains,
    };
}

// TRAIN MOVEMENTS

const AUTO_FLAGS: Record<string, boolean> = { '1': true, '0': false };

// Returns null when the train is unknown for that date
export function parseTrainMovements(xml: string, includeTimingPoints: boolean): TrainStop[] | null {
    const rows = parseList(xml, 'ArrayOfObjTrainMovements', 'objTrainMovements');

    if (rows.length === 0) {
        return null;
    }

    const currentRow = rows.find((row) => text(row, 'StopType') === 'C');
    const currentOrder = currentRow ? toNumber(text(currentRow, 'LocationOrder')) : null;

    const stops: TrainStop[] = [];

    for (const row of rows) {
        const locationType = locationTypeName(text(row, 'LocationType'));
        if (locationType === 'Timing Point' && !includeTimingPoints) {
            continue;
        }

        const locationOrder = toNumber(text(row, 'LocationOrder'));
        const arrival = optionalText(row, 'Arrival');
        const departure = optionalText(row, 'Departure');

        let stopType: StopType;
        switch (text(row, 'StopType')) {
            case 'C': stopType = 'Current'; break;
            case 'N': stopType = 'Next'; break;
            default:
                if (currentOrder !== null) {
                    stopType = locationOrder < currentOrder ? 'Past' : 'Future';
                }
                else {
                    // No current location (finished or not started): fall back to recorded times
                    stopType = arrival || departure ? 'Past' : 'Future';
                }
        }

        const stop: TrainStop = {
            locationCode: text(row, 'LocationCode'),
            locationFullName: text(row, 'LocationFullName'),
            locationOrder,
            locationType,
            origin: text(row, 'TrainOrigin'),
            destination: text(row, 'TrainDestination'),
            stopType,
        };

        if (locationType !== 'Origin') {
            stop.scheduledArrival = text(row, 'ScheduledArrival');
            stop.expectedArrival = text(row, 'ExpectedArrival');
        }
        if (locationType !== 'Destination') {
            stop.scheduledDeparture = text(row, 'ScheduledDeparture');
            stop.expectedDeparture = text(row, 'ExpectedDeparture');
        }

        // Actual times only exist once the train has passed the location
        if (arrival) {
            stop.arrival = arrival;
        }
        if (departure) {
            stop.departure = departure;
        }

        const autoArrival = AUTO_FLAGS[text(row, 'AutoArrival')];
        if (autoArrival !== undefined) {
            stop.autoArrival = autoArrival;
        }
        const autoDepart = AUTO_FLAGS[text(row, 'AutoDepart')];
        if (autoDepart !== undefined) {
            stop.autoDepart = autoDepart;
        }

        stops.push(stop);
    }

    return stops;
}
