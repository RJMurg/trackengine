// Client for the Irish Rail realtime API (http://api.irishrail.ie/realtime/)

import { TtlCache } from './cache.ts';
import { UpstreamError } from './errors.ts';
import {
    dedupeStations,
    parseStationBoard,
    parseStations,
    parseStationsFilter,
    parseTrainMovements,
    parseTrains,
} from './parser.ts';
import type { ServiceType, Station, StationBoard, StationSearchResult, Train, TrainStop } from './types.ts';

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const HOUR = 60 * MINUTE;

// How long each kind of response is reused before asking Irish Rail again
const TTL = {
    stations: 6 * HOUR,
    stationSearch: HOUR,
    live: 20 * SECOND,
    movements: MINUTE,
};

export interface IrishRailClientOptions {
    baseUrl?: string;
    timeoutMs?: number;
    fetch?: typeof fetch;
}

export class IrishRailClient {
    #baseUrl: string;
    #timeoutMs: number;
    #fetch: typeof fetch;
    #cache = new TtlCache();

    constructor(options: IrishRailClientOptions = {}) {
        this.#baseUrl = options.baseUrl ?? 'https://api.irishrail.ie/realtime/realtime.asmx/';
        this.#timeoutMs = options.timeoutMs ?? 10 * SECOND;
        this.#fetch = options.fetch ?? fetch;
    }

    // Fetches raw XML from an endpoint, bypassing the cache
    async request(endpoint: string, params: Record<string, string | number> = {}): Promise<string> {
        const url = new URL(endpoint, this.#baseUrl);
        for (const [key, value] of Object.entries(params)) {
            url.searchParams.set(key, String(value));
        }

        let response: Response;
        try {
            response = await this.#fetch(url, { signal: AbortSignal.timeout(this.#timeoutMs) });
        }
        catch (err) {
            if (err instanceof DOMException && err.name === 'TimeoutError') {
                throw new UpstreamError('Irish Rail API timed out', 504);
            }
            throw new UpstreamError(`Irish Rail API unreachable: ${(err as Error).message}`);
        }

        if (!response.ok) {
            throw new UpstreamError(`Irish Rail API responded with ${response.status}`);
        }

        return response.text();
    }

    #cached<T>(ttlMs: number, endpoint: string, params: Record<string, string | number>, parse: (xml: string) => T): Promise<T> {
        const key = endpoint + '?' + new URLSearchParams(Object.entries(params).map(([k, v]) => [k, String(v)]));
        return this.#cache.getOrLoad(key, ttlMs, async () => parse(await this.request(endpoint, params)));
    }

    // Every station code, including duplicate codes for the same station
    allStationCodes(type: ServiceType = 'A'): Promise<Station[]> {
        return this.#cached(TTL.stations, 'getAllStationsXML_WithStationType', { StationType: type }, parseStations);
    }

    async stations(type: ServiceType = 'A'): Promise<Station[]> {
        return dedupeStations(await this.allStationCodes(type));
    }

    searchStations(text: string): Promise<StationSearchResult[]> {
        return this.#cached(TTL.stationSearch, 'getStationsFilterXML', { StationText: text.toLowerCase() }, parseStationsFilter);
    }

    stationBoard(stationCode: string, minutes: number): Promise<StationBoard | null> {
        return this.#cached(TTL.live, 'getStationDataByCodeXML_WithNumMins', { StationCode: stationCode, NumMins: minutes }, parseStationBoard);
    }

    trains(type: ServiceType = 'A'): Promise<Train[]> {
        return this.#cached(TTL.live, 'getCurrentTrainsXML_WithTrainType', { TrainType: type }, parseTrains);
    }

    // date is in the upstream format, "DD Mon YYYY"
    async trainMovements(trainId: string, date: string, includeTimingPoints: boolean): Promise<TrainStop[] | null> {
        const stops = await this.#cached(TTL.movements, 'getTrainMovementsXML', { TrainId: trainId, TrainDate: date }, (xml) => parseTrainMovements(xml, true));
        return includeTimingPoints || !stops ? stops : stops.filter((stop) => stop.locationType !== 'Timing Point');
    }
}
