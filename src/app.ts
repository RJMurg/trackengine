import express from 'express';
import type { ErrorRequestHandler, Request, RequestHandler } from 'express';
import { rateLimit } from 'express-rate-limit';
import { HttpError, NotFoundError } from './errors.ts';
import type { IrishRailClient } from './irishrail.ts';
import { summariseRoutes } from './parser.ts';
import type { Station, StationBoard } from './types.ts';
import {
    parseHistoryDate,
    parseIncludeTimingPoints,
    parseMinutes,
    parseServiceType,
    parseTrainId,
    SERVICE_TYPE_NAMES,
} from './validation.ts';

export interface AppOptions {
    client: IrishRailClient;
    // Requests per minute per IP; 0 disables rate limiting
    rateLimitPerMinute?: number;
    // Passed to Express's 'trust proxy' setting when running behind a proxy
    trustProxy?: boolean | number | string;
    // Upstream latency above which /other/status reports 'slow'
    slowThresholdMs?: number;
}

// Endpoints used to be POST-only. POST still works but is deprecated.
const POST_DEPRECATED_AT = `@${Date.UTC(2026, 9, 28) / 1000}`;

function param(req: Request, name: string): string | undefined {
    return (req.params as Record<string, string | undefined>)[name];
}

// Station names in the URL are matched ignoring case and spacing around brackets
function normaliseName(name: string): string {
    return name.toLowerCase().replace(/\s+/g, ' ').replace(/\(\s*/g, '(').replace(/\s*\)/g, ')').trim();
}

export function createApp(options: AppOptions): express.Express {
    const { client, rateLimitPerMinute = 120, trustProxy = false, slowThresholdMs = 1000 } = options;
    const app = express();

    app.set('trust proxy', trustProxy);
    app.disable('x-powered-by');

    // Liveness check for container orchestration; deliberately not rate limited
    app.get('/healthz', (_req, res) => {
        res.json({ ok: true });
    });

    if (rateLimitPerMinute > 0) {
        app.use(rateLimit({
            windowMs: 60 * 1000,
            limit: rateLimitPerMinute,
            standardHeaders: 'draft-8',
            legacyHeaders: false,
            message: { message: 'Too many requests', status: 429 },
        }));
    }

    function route(path: string, handler: RequestHandler): void {
        app.get(path, handler);
        app.post(path, (req, res, next) => {
            res.set('Deprecation', POST_DEPRECATED_AT);
            return handler(req, res, next);
        });
    }

    async function findStationByCode(code: string): Promise<Station> {
        const stations = await client.allStationCodes();
        const station = stations.find((s) => s.code.toLowerCase() === code.trim().toLowerCase());
        if (!station) {
            throw new NotFoundError('Station not found');
        }
        return station;
    }

    async function findStationByName(name: string): Promise<Station> {
        const wanted = normaliseName(name);
        const stations = await client.stations();
        const station = stations.find((s) => normaliseName(s.name) === wanted)
            ?? stations.find((s) => s.alias !== null && normaliseName(s.alias) === wanted);
        if (!station) {
            throw new NotFoundError('Station not found, try /stations/filter/:text to search');
        }
        return station;
    }

    // A station with nothing due in the window is still a valid answer, not a 404
    async function boardFor(station: Station, minutes: number): Promise<StationBoard> {
        return await client.stationBoard(station.code, minutes)
            ?? { stationName: station.name, stationCode: station.code, trains: [] };
    }

    // STATION endpoints

    route('/stations', async (_req, res) => {
        res.json({ stations: await client.stations() });
    });

    route('/stations/type/:stationType', async (req, res) => {
        const type = parseServiceType(param(req, 'stationType'));
        res.json({ stations: await client.stations(type) });
    });

    route('/stations/code/:stationCode{/:time}', async (req, res) => {
        const minutes = parseMinutes(param(req, 'time'));
        const station = await findStationByCode(param(req, 'stationCode')!);
        res.json({ station: await boardFor(station, minutes) });
    });

    route('/stations/name/:stationName{/:time}', async (req, res) => {
        const minutes = parseMinutes(param(req, 'time'));
        const station = await findStationByName(param(req, 'stationName')!);
        res.json({ station: await boardFor(station, minutes) });
    });

    route('/stations/filter/:text', async (req, res) => {
        res.json({ stations: await client.searchStations(param(req, 'text')!) });
    });

    route('/stations/info/:stationCode', async (req, res) => {
        const station = await findStationByCode(param(req, 'stationCode')!);

        const typeCodes = Object.keys(SERVICE_TYPE_NAMES) as (keyof typeof SERVICE_TYPE_NAMES)[];
        const [board, ...typeLists] = await Promise.all([
            boardFor(station, 90),
            ...typeCodes.map((type) => client.allStationCodes(type)),
        ]);

        const types = typeCodes.filter((_type, i) => typeLists[i]!.some((s) => s.code === station.code))
            .map((type) => SERVICE_TYPE_NAMES[type]);

        const trains = board.trains;
        const next = trains.reduce<typeof trains[number] | null>((soonest, train) => (!soonest || train.dueIn < soonest.dueIn ? train : soonest), null);

        res.json({
            station: {
                ...station,
                types,
                next90Minutes: {
                    trains: trains.length,
                    averageLate: trains.length ? Math.round(trains.reduce((sum, t) => sum + t.late, 0) / trains.length) : null,
                    nextTrain: next,
                },
            },
        });
    });

    // TRAIN endpoints

    route('/trains', async (_req, res) => {
        res.json({ trains: await client.trains() });
    });

    route('/trains/id/:id', async (req, res) => {
        const id = parseTrainId(param(req, 'id')!);
        const train = (await client.trains()).find((t) => t.trainCode.toUpperCase() === id);
        if (!train) {
            throw new NotFoundError('Train not found');
        }
        res.json({ train });
    });

    route('/trains/type/:type', async (req, res) => {
        const type = parseServiceType(param(req, 'type'));
        res.json({ trains: await client.trains(type) });
    });

    route('/trains/routes', async (_req, res) => {
        res.json({ routes: summariseRoutes(await client.trains()) });
    });

    route('/trains/history/:id/:date{/:type}', async (req, res) => {
        const id = parseTrainId(param(req, 'id')!);
        const date = parseHistoryDate(param(req, 'date')!);
        const includeTimingPoints = parseIncludeTimingPoints(param(req, 'type'));

        const train = await client.trainMovements(id, date, includeTimingPoints);
        if (!train) {
            throw new NotFoundError('Train not found');
        }
        res.json({ train });
    });

    // OTHER endpoints

    route('/other/status', async (_req, res) => {
        const start = performance.now();
        try {
            // Deliberately uncached, so this measures Irish Rail itself
            await client.request('getStationsFilterXML', { StationText: 'bray' });
        }
        catch (err) {
            res.status(503).json({ message: (err as Error).message, status: 503, upstream: 'down', timestamp: new Date() });
            return;
        }
        const delay = Math.round(performance.now() - start);

        res.json({ upstream: delay > slowThresholdMs ? 'slow' : 'ok', delayMs: delay, timestamp: new Date() });
    });

    route('/other/network', async (_req, res) => {
        const [stations, trains] = await Promise.all([client.stations(), client.trains()]);
        const running = trains.filter((train) => train.currentStatus === 'Running');
        const delays = running.flatMap((train) => (train.late === undefined ? [] : [train.late]));

        res.json({
            stations: stations.length,
            trains: trains.length,
            running: running.length,
            averageDelay: delays.length ? Math.round(delays.reduce((a, b) => a + b, 0) / delays.length) : null,
        });
    });

    app.use((_req, _res, next) => {
        next(new NotFoundError('Endpoint not found'));
    });

    const errorHandler: ErrorRequestHandler = (err, req, res, _next) => {
        if (err instanceof HttpError) {
            if (err.status >= 500) {
                console.error(`${req.method} ${req.originalUrl}: ${err.message}`);
            }
            res.status(err.status).json({ message: err.message, status: err.status });
            return;
        }

        console.error(`${req.method} ${req.originalUrl}:`, err);
        res.status(500).json({ message: 'Internal server error', status: 500 });
    };
    app.use(errorHandler);

    return app;
}
