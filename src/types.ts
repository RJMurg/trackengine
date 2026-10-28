// Shapes returned by the TrackEngine API. Times are Irish local time ("HH:MM" or
// "HH:MM:SS"), dates are ISO "YYYY-MM-DD".

export interface Station {
    name: string;
    code: string;
    id: number;
    alias: string | null;
    latitude: number;
    longitude: number;
}

export interface StationSearchResult {
    stationName: string;
    stationCode: string;
}

export type TrainStatus = 'Running' | 'Not running' | 'Terminated' | (string & {});

export interface Train {
    trainCode: string;
    trainDate: string | null;
    direction: string;
    currentStatus: TrainStatus;
    origin: string | null;
    destination: string | null;
    originTime: string | null;
    destinationTime?: string;
    late?: number;
    currentMessage?: string;
    latitude: number;
    longitude: number;
    publicMessage: string;
}

export type LocationType = 'Origin' | 'Destination' | 'Stop' | 'Timing Point' | (string & {});

export interface StationTrain {
    trainCode: string;
    trainDate: string | null;
    origin: string;
    destination: string;
    originTime: string;
    destinationTime: string;
    status: string;
    lastLocation: string | null;
    dueIn: number;
    late: number;
    expectedArrival?: string;
    expectedDeparture?: string;
    scheduledArrival?: string;
    scheduledDeparture?: string;
    direction: string;
    trainType: string;
    locationType: LocationType;
}

export interface StationBoard {
    stationName: string;
    stationCode: string;
    trains: StationTrain[];
}

export type StopType = 'Past' | 'Current' | 'Next' | 'Future';

export interface TrainStop {
    locationCode: string;
    locationFullName: string;
    locationOrder: number;
    locationType: LocationType;
    origin: string;
    destination: string;
    scheduledArrival?: string;
    scheduledDeparture?: string;
    expectedArrival?: string;
    expectedDeparture?: string;
    arrival?: string;
    departure?: string;
    autoArrival?: boolean;
    autoDepart?: boolean;
    stopType: StopType;
}

export interface Route {
    origin: string | null;
    destination: string | null;
    direction: string;
    amount: number;
}

// Single-letter codes the upstream API uses for station and train types
export type ServiceType = 'A' | 'M' | 'S' | 'D';
