declare module "zmodem.js" {
    export interface Detection {
        confirm(): Session;
        deny(): void;
        get_session_role(): "receive" | "send";
    }

    export interface FileDetails {
        name: string;
        size: number;
        mtime: Date;
        files_remaining: number;
        bytes_remaining: number;
    }

    export interface Offer {
        get_details(): {
            name: string;
            size: number;
            mtime: Date;
            mode: number;
            serial: number;
            files_remaining: number;
            bytes_remaining: number;
        };
        on(event: "input", callback: (octets: number[]) => void): void;
        accept(): Promise<void>;
        skip(): void;
    }

    export interface Transfer {
        send(chunk: Uint8Array | number[]): void;
        end(chunk?: Uint8Array | number[]): Promise<void>;
        get_offset(): number;
    }

    export interface Session {
        type: "send" | "receive";
        set_sender(sender: (octets: number[]) => void): Session;
        consume(input: ArrayLike<number>): void;
        on(event: "offer", callback: (offer: Offer) => void): void;
        on(event: "session_end", callback: () => void): void;
        start(): void;
        send_offer(details: FileDetails): Promise<Transfer | undefined>;
        close(): Promise<void>;
        abort(): void;
    }

    export const Session: {
        parse(octets: number[]): Session | undefined;
    };

    export interface SentryOptions {
        to_terminal(octets: number[]): void;
        sender(octets: number[]): void;
        on_detect(detection: Detection): void;
        on_retract(): void;
    }

    export class Sentry {
        constructor(options: SentryOptions);
        consume(input: ArrayLike<number>): void;
    }
}
