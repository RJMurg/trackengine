// Errors carrying the HTTP status they should be reported with
export class HttpError extends Error {
    status: number;

    constructor(status: number, message: string) {
        super(message);
        this.name = 'HttpError';
        this.status = status;
    }
}

export class NotFoundError extends HttpError {
    constructor(message: string) {
        super(404, message);
        this.name = 'NotFoundError';
    }
}

export class BadRequestError extends HttpError {
    constructor(message: string) {
        super(400, message);
        this.name = 'BadRequestError';
    }
}

// The Irish Rail API failed or timed out
export class UpstreamError extends HttpError {
    constructor(message: string, status = 502) {
        super(status, message);
        this.name = 'UpstreamError';
    }
}
