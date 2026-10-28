import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { describe, it } from 'node:test';
import {
    dedupeStations,
    parseStationBoard,
    parseStations,
    parseStationsFilter,
    parseTrainMovements,
    parseTrains,
    summariseRoutes,
    toIrishRailDate,
    toIsoDate,
} from '../src/parser.ts';

const fixture = (name: string) => readFileSync(new URL(`./fixtures/${name}`, import.meta.url), 'utf8');

const NS = 'xmlns="http://api.irishrail.ie/realtime/"';

function trainsXml(...trains: { status: string; message: string; code?: string }[]): string {
    const items = trains.map((t) => `<objTrainPositions>
        <TrainStatus>${t.status}</TrainStatus><TrainLatitude>53.3</TrainLatitude><TrainLongitude>-6.2</TrainLongitude>
        <TrainCode>${t.code ?? 'P709'}</TrainCode><TrainDate>28 Oct 2026</TrainDate>
        <PublicMessage>${t.message}</PublicMessage><Direction>Southbound</Direction>
    </objTrainPositions>`);
    return `<?xml version="1.0" encoding="utf-8"?><ArrayOfObjTrainPositions ${NS}>${items.join('')}</ArrayOfObjTrainPositions>`;
}

describe('dates', () => {
    it('converts between upstream and ISO dates', () => {
        assert.equal(toIsoDate('28 Oct 2026'), '2026-10-28');
        assert.equal(toIsoDate('3 Aug 2023'), '2023-08-03');
        assert.equal(toIsoDate('nonsense'), null);
        assert.equal(toIrishRailDate('2023-08-03'), '03 Aug 2023');
    });
});

describe('parseTrains', () => {
    it('parses every train in a real response', () => {
        const trains = parseTrains(fixture('trains.xml'));
        assert.equal(trains.length, 73);

        for (const train of trains) {
            assert.equal(typeof train.latitude, 'number');
            assert.ok(train.origin, `origin missing for ${train.trainCode}`);
            assert.ok(train.destination, `destination missing for ${train.trainCode}`);
            assert.equal(train.destination, train.destination.trim());
        }
    });

    it('parses a running train', () => {
        const [train] = parseTrains(trainsXml({ status: 'R', message: 'P709\\n11:05 - Dundalk to Dublin Connolly (-2 mins late)\\nDeparted Dundalk next stop Drogheda' }));
        assert.deepEqual(train, {
            trainCode: 'P709',
            trainDate: '2026-10-28',
            direction: 'Southbound',
            currentStatus: 'Running',
            origin: 'Dundalk',
            destination: 'Dublin Connolly',
            originTime: '11:05',
            late: -2,
            currentMessage: 'Departed Dundalk next stop Drogheda',
            latitude: 53.3,
            longitude: -6.2,
            publicMessage: 'P709\n11:05 - Dundalk to Dublin Connolly (-2 mins late)\nDeparted Dundalk next stop Drogheda',
        });
    });

    it('parses a terminated train without a space before the delay', () => {
        const [train] = parseTrains(trainsXml({ status: 'T', message: 'E260\\n10:33 - Dublin Connolly to Bray(8 mins late)\\nTERMINATED Bray at 11:25' }));
        assert.equal(train!.destination, 'Bray');
        assert.equal(train!.late, 8);
        assert.equal(train!.destinationTime, '11:25');
        assert.equal(train!.currentMessage, undefined);
    });

    it('parses a train that has not departed', () => {
        const [train] = parseTrains(trainsXml({ status: 'N', message: 'A213\\nCork to Dublin Heuston\\nExpected Departure 11:25' }));
        assert.equal(train!.currentStatus, 'Not running');
        assert.equal(train!.origin, 'Cork');
        assert.equal(train!.destination, 'Dublin Heuston');
        assert.equal(train!.originTime, '11:25');
        assert.equal(train!.late, undefined);
    });

    it('handles a single train', () => {
        assert.equal(parseTrains(trainsXml({ status: 'N', message: 'A\\nCork to Mallow\\nExpected Departure 11:25' })).length, 1);
    });

    it('handles no trains', () => {
        assert.deepEqual(parseTrains(`<ArrayOfObjTrainPositions ${NS} />`), []);
    });

    it('keeps unknown statuses and malformed messages instead of throwing', () => {
        const trains = parseTrains(trainsXml(
            { status: 'X', message: 'Something new' },
            { status: 'R', message: 'P1\\ngarbage' },
        ));
        assert.equal(trains[0]!.currentStatus, 'X');
        assert.equal(trains[0]!.origin, null);
        assert.equal(trains[1]!.origin, null);
        assert.equal(trains[1]!.late, undefined);
    });
});

describe('summariseRoutes', () => {
    it('groups trains by origin, destination and direction', () => {
        const trains = parseTrains(trainsXml(
            { status: 'R', message: 'A\\n10:00 - Bray to Howth (0 mins late)\\nx' },
            { status: 'T', message: 'B\\n09:00 - Bray to Howth(1 mins late)\\nTERMINATED Howth at 10:00' },
            { status: 'R', message: 'C\\n10:00 - Howth to Bray (0 mins late)\\nx' },
        ));
        assert.deepEqual(summariseRoutes(trains), [
            { origin: 'Bray', destination: 'Howth', direction: 'Southbound', amount: 2 },
            { origin: 'Howth', destination: 'Bray', direction: 'Southbound', amount: 1 },
        ]);
    });
});

describe('stations', () => {
    it('parses stations with numeric coordinates', () => {
        const stations = parseStations(fixture('stations.xml'));
        assert.equal(stations.length, 171);
        assert.deepEqual(stations[0], { name: 'Belfast', code: 'BFSTC', id: 228, alias: null, latitude: 54.6123, longitude: -5.91744 });
    });

    it('dedupes stations by name, keeping the lowest ID', () => {
        const stations = dedupeStations(parseStations(fixture('stations.xml')));
        const adamstown = stations.filter((s) => s.name === 'Adamstown');
        assert.equal(adamstown.length, 1);
        assert.equal(adamstown[0]!.code, 'ADMTN');
        assert.equal(new Set(stations.map((s) => s.name)).size, stations.length);
    });

    it('parses a single search result and trims codes', () => {
        assert.deepEqual(parseStationsFilter(fixture('filter.xml')), [{ stationName: 'Bray', stationCode: 'BRAY' }]);
    });

    it('handles empty search results', () => {
        assert.deepEqual(parseStationsFilter(`<ArrayOfObjStationFilter ${NS} />`), []);
    });
});

describe('parseStationBoard', () => {
    it('parses a station board', () => {
        const board = parseStationBoard(fixture('station.xml'))!;
        assert.equal(board.stationName, 'Dublin Connolly');
        assert.equal(board.stationCode, 'CNLLY');
        assert.equal(board.trains.length, 48);

        const first = board.trains[0]!;
        assert.equal(first.trainCode, 'P412');
        assert.equal(first.dueIn, 2);
        assert.equal(first.late, 0);
        assert.equal(first.lastLocation, 'Departed North Strand Junction');
        assert.equal(first.expectedArrival, '16:13');
        assert.equal(first.expectedDeparture, '16:14');

        const origin = board.trains.find((t) => t.locationType === 'Origin')!;
        assert.equal(origin.expectedArrival, undefined);
        assert.ok(origin.expectedDeparture);

        const destination = board.trains.find((t) => t.locationType === 'Destination')!;
        assert.equal(destination.expectedDeparture, undefined);
        assert.ok(destination.expectedArrival);
    });

    it('returns null for an empty board', () => {
        assert.equal(parseStationBoard(`<ArrayOfObjStationData ${NS} />`), null);
    });
});

describe('parseTrainMovements', () => {
    it('classifies stops around the current location', () => {
        const stops = parseTrainMovements(fixture('movements.xml'), true)!;
        assert.equal(stops.length, 33);
        assert.equal(stops[0]!.stopType, 'Current');
        assert.equal(stops[1]!.stopType, 'Next');
        assert.ok(stops.slice(2).every((s) => s.stopType === 'Future'));
        assert.equal(stops[0]!.scheduledArrival, undefined);
        assert.equal(stops.at(-1)!.scheduledDeparture, undefined);
    });

    it('can leave out timing points', () => {
        const stops = parseTrainMovements(fixture('movements.xml'), false)!;
        assert.equal(stops.length, 28);
        assert.ok(stops.every((s) => s.locationType !== 'Timing Point'));
    });

    it('marks stops of a finished train as past using recorded times', () => {
        const stops = parseTrainMovements(fixture('movements-complete.xml'), false)!;
        const origin = stops[0]!;
        assert.equal(origin.locationType, 'Origin');
        assert.equal(origin.stopType, 'Past');
        assert.equal(origin.departure, '12:26:00');
        assert.equal(origin.autoDepart, false);

        const stop = stops[1]!;
        assert.equal(stop.arrival, '12:44:54');
        assert.equal(stop.autoArrival, true);
    });

    it('returns null for an unknown train', () => {
        assert.equal(parseTrainMovements(`<ArrayOfObjTrainMovements ${NS} />`, true), null);
    });
});
