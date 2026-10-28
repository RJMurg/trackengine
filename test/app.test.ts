import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import type { AddressInfo } from 'node:net';
import { after, before, beforeEach, describe, it } from 'node:test';
import { createApp } from '../src/app.ts';
import { IrishRailClient } from '../src/irishrail.ts';

const fixture = (name: string) => readFileSync(new URL(`./fixtures/${name}`, import.meta.url), 'utf8');
const empty = (root: string) => `<?xml version="1.0" encoding="utf-8"?><${root} xmlns="http://api.irishrail.ie/realtime/" />`;

// Serves fixtures in place of the Irish Rail API
let upstreamDown = false;
const upstreamCalls: URL[] = [];

const fakeFetch: typeof fetch = async (input) => {
    const url = new URL(input instanceof Request ? input.url : input);
    upstreamCalls.push(url);

    if (upstreamDown) {
        return new Response('Service unavailable', { status: 503 });
    }

    const endpoint = url.pathname.split('/').at(-1);
    const params = url.searchParams;

    switch (endpoint) {
        case 'getAllStationsXML_WithStationType':
            // Pretend every station is mainline and nothing else exists
            return new Response(['A', 'M'].includes(params.get('StationType')!) ? fixture('stations.xml') : empty('ArrayOfObjStation'));
        case 'getCurrentTrainsXML_WithTrainType':
            return new Response(fixture('trains.xml'));
        case 'getStationsFilterXML':
            return new Response(params.get('StationText') === 'bray' ? fixture('filter.xml') : empty('ArrayOfObjStationFilter'));
        case 'getStationDataByCodeXML_WithNumMins':
            return new Response(params.get('StationCode') === 'CNLLY' ? fixture('station.xml') : empty('ArrayOfObjStationData'));
        case 'getTrainMovementsXML':
            return new Response(params.get('TrainId') === 'A215' && params.get('TrainDate') === '28 Oct 2026'
                ? fixture('movements-complete.xml')
                : empty('ArrayOfObjTrainMovements'));
        default:
            return new Response('Not found', { status: 404 });
    }
};

let baseUrl: string;
let server: ReturnType<ReturnType<typeof createApp>['listen']>;

function startServer(rateLimitPerMinute = 0) {
    const app = createApp({ client: new IrishRailClient({ fetch: fakeFetch }), rateLimitPerMinute });
    return new Promise<typeof server>((resolve) => {
        const s = app.listen(0, () => resolve(s));
    });
}

before(async () => {
    server = await startServer();
    baseUrl = `http://127.0.0.1:${(server.address() as AddressInfo).port}`;
});

after(() => {
    server.close();
});

beforeEach(() => {
    upstreamDown = false;
    upstreamCalls.length = 0;
});

async function get(path: string, method = 'GET') {
    const res = await fetch(baseUrl + path, { method });
    return { status: res.status, headers: res.headers, body: await res.json() as any };
}

describe('stations', () => {
    it('lists unique stations', async () => {
        const { status, body } = await get('/stations');
        assert.equal(status, 200);
        assert.equal(body.stations.length, new Set(body.stations.map((s: any) => s.name)).size);
        assert.equal(body.status, undefined);
    });

    it('rejects an unknown station type', async () => {
        const { status, body } = await get('/stations/type/monorail');
        assert.equal(status, 400);
        assert.match(body.message, /Invalid type/);
    });

    it('returns a station board by code, case-insensitively', async () => {
        const { status, body } = await get('/stations/code/cnlly/30');
        assert.equal(status, 200);
        assert.equal(body.station.stationName, 'Dublin Connolly');
        assert.equal(upstreamCalls.at(-1)!.searchParams.get('NumMins'), '30');
    });

    it('returns an empty board for a real station with no trains', async () => {
        const { status, body } = await get('/stations/code/BRAY');
        assert.deepEqual([status, body], [200, { station: { stationName: 'Bray', stationCode: 'BRAY', trains: [] } }]);
    });

    it('accepts duplicate station codes', async () => {
        assert.equal((await get('/stations/code/ADAMS')).status, 200);
    });

    it('404s an unknown station', async () => {
        assert.equal((await get('/stations/code/NOPE')).status, 404);
        assert.equal((await get('/stations/name/Atlantis')).status, 404);
    });

    it('validates the time window', async () => {
        for (const time of ['0', '91', 'abc', '1.5']) {
            assert.equal((await get(`/stations/code/CNLLY/${time}`)).status, 400, time);
        }
    });

    it('finds stations by name or alias', async () => {
        const byName = await get('/stations/name/dublin%20connolly');
        assert.equal(byName.status, 200);
        assert.equal(byName.body.station.stationCode, 'CNLLY');

        const byAlias = await get('/stations/name/Connolly');
        assert.equal(byAlias.body.station.stationCode, 'CNLLY');
    });

    it('searches stations and returns an empty list for no matches', async () => {
        assert.deepEqual((await get('/stations/filter/Bray')).body, { stations: [{ stationName: 'Bray', stationCode: 'BRAY' }] });
        assert.deepEqual(await get('/stations/filter/zzz').then((r) => [r.status, r.body]), [200, { stations: [] }]);
    });

    it('encodes user input in upstream requests', async () => {
        await get('/stations/filter/a%26StationText%3Dbray');
        assert.equal(upstreamCalls.at(-1)!.searchParams.get('StationText'), 'a&stationtext=bray');
    });

    it('returns station info', async () => {
        const { status, body } = await get('/stations/info/CNLLY');
        assert.equal(status, 200);
        assert.equal(body.station.name, 'Dublin Connolly');
        assert.deepEqual(body.station.types, ['Mainline']);
        assert.equal(body.station.next90Minutes.trains, 48);
        assert.ok(body.station.next90Minutes.nextTrain.dueIn <= 2);
    });
});

describe('trains', () => {
    it('lists trains with numeric fields', async () => {
        const { body } = await get('/trains');
        assert.equal(body.trains.length, 73);
        assert.equal(typeof body.trains[0].latitude, 'number');
    });

    it('finds a train by ID', async () => {
        const { status, body } = await get('/trains/id/d571');
        assert.equal(status, 200);
        assert.equal(body.train.trainCode, 'D571');
        assert.equal((await get('/trains/id/ZZZ9')).status, 404);
        assert.equal((await get('/trains/id/bad%20id')).status, 400);
    });

    it('validates the train type', async () => {
        assert.equal((await get('/trains/type/dart')).status, 200);
        assert.equal(upstreamCalls.at(-1)!.searchParams.get('TrainType'), 'D');
        assert.equal((await get('/trains/type/rocket')).status, 400);
    });

    it('summarises routes', async () => {
        const { body } = await get('/trains/routes');
        const total = body.routes.reduce((sum: number, r: any) => sum + r.amount, 0);
        assert.equal(total, 73);
    });

    it('returns train history for either date format', async () => {
        const dmy = await get('/trains/history/A215/28-10-2026/stops');
        const iso = await get('/trains/history/a215/2026-10-28/stops');
        assert.equal(dmy.status, 200);
        assert.deepEqual(dmy.body, iso.body);
        assert.ok(dmy.body.train.every((s: any) => s.locationType !== 'Timing Point'));

        const all = await get('/trains/history/A215/28-10-2026');
        assert.ok(all.body.train.length > dmy.body.train.length);
    });

    it('validates history parameters', async () => {
        assert.equal((await get('/trains/history/A215/31-02-2026')).status, 400);
        assert.equal((await get('/trains/history/A215/foo')).status, 400);
        assert.equal((await get('/trains/history/A215/28-10-2026/bogus')).status, 400);
        assert.equal((await get('/trains/history/A999/28-10-2026')).status, 404);
    });
});

describe('other', () => {
    it('reports network stats over running trains only', async () => {
        const { body } = await get('/other/network');
        assert.equal(body.trains, 73);
        assert.equal(body.running, 60);
        assert.equal(typeof body.averageDelay, 'number');
    });

    it('reports upstream status', async () => {
        const ok = await get('/other/status');
        assert.equal(ok.status, 200);
        assert.equal(ok.body.upstream, 'ok');

        upstreamDown = true;
        const down = await get('/other/status');
        assert.equal(down.status, 503);
        assert.equal(down.body.upstream, 'down');
    });

    it('has a liveness check', async () => {
        assert.deepEqual((await get('/healthz')).body, { ok: true });
    });
});

describe('behaviour', () => {
    it('still accepts deprecated POST requests', async () => {
        const { status, headers } = await get('/trains/routes', 'POST');
        assert.equal(status, 200);
        assert.match(headers.get('deprecation')!, /^@\d+$/);
    });

    it('caches upstream responses', async () => {
        await get('/stations');
        upstreamCalls.length = 0;
        await get('/stations');
        assert.equal(upstreamCalls.length, 0);
    });

    it('reports upstream failures as 502 and keeps serving', async () => {
        upstreamDown = true;
        const { status, body } = await get('/stations/filter/uncached');
        assert.equal(status, 502);
        assert.match(body.message, /503/);

        upstreamDown = false;
        assert.equal((await get('/stations/filter/uncached')).status, 200);
    });

    it('returns JSON 404s for unknown endpoints', async () => {
        const { status, body } = await get('/nope');
        assert.deepEqual([status, body], [404, { message: 'Endpoint not found', status: 404 }]);
    });

    it('rate limits when enabled', async () => {
        const limited = await startServer(2);
        const url = `http://127.0.0.1:${(limited.address() as AddressInfo).port}/trains/routes`;
        try {
            const statuses = [];
            for (let i = 0; i < 3; i++) {
                statuses.push((await fetch(url)).status);
            }
            assert.deepEqual(statuses, [200, 200, 429]);
        }
        finally {
            limited.close();
        }
    });
});
