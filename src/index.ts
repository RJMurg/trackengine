import { createApp } from './app.ts';
import { IrishRailClient } from './irishrail.ts';

function envNumber(name: string, fallback: number): number {
    const value = process.env[name];
    if (value === undefined || value === '') {
        return fallback;
    }

    const parsed = Number(value);
    if (!Number.isFinite(parsed)) {
        throw new Error(`${name} must be a number, got '${value}'`);
    }
    return parsed;
}

// TRUST_PROXY accepts a hop count ("1"), "true", or a list of addresses
function envTrustProxy(): boolean | number | string {
    const value = process.env.TRUST_PROXY;
    if (!value || value === 'false') {
        return false;
    }
    if (value === 'true') {
        return true;
    }
    return /^\d+$/.test(value) ? Number(value) : value;
}

const PORT = envNumber('PORT', 3555);

const app = createApp({
    client: new IrishRailClient({ timeoutMs: envNumber('UPSTREAM_TIMEOUT_MS', 10_000) }),
    rateLimitPerMinute: envNumber('RATE_LIMIT_PER_MINUTE', 120),
    trustProxy: envTrustProxy(),
});

const server = app.listen(PORT, () => {
    console.log(`Listening on port ${PORT}`);
});

// Docker sends SIGTERM on stop; let in-flight requests finish first
for (const signal of ['SIGTERM', 'SIGINT'] as const) {
    process.on(signal, () => {
        server.close(() => process.exit(0));
        setTimeout(() => process.exit(0), 5000).unref();
    });
}
