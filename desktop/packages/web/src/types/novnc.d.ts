// The parts of noVNC (https://github.com/novnc/noVNC, MPL-2.0) that the app uses. The package has no types of its own.
declare module '@novnc/novnc' {
  export interface RfbOptions {
    shared?: boolean;
    credentials?: { username?: string; password?: string; target?: string };
    repeaterID?: string;
    wsProtocols?: string[];
  }

  /** An RFB (VNC) client that draws into the element it is given. */
  export default class RFB extends EventTarget {
    /** `urlOrChannel`: a WebSocket URL, or an object with a WebSocket's properties and methods. */
    constructor(target: HTMLElement, urlOrChannel: string | object, options?: RfbOptions);

    viewOnly: boolean;
    focusOnClick: boolean;
    clipViewport: boolean;
    dragViewport: boolean;
    scaleViewport: boolean;
    resizeSession: boolean;
    showDotCursor: boolean;
    background: string;
    qualityLevel: number;
    compressionLevel: number;
    readonly capabilities: { power: boolean };
    readonly clippingViewport: boolean;

    disconnect(): void;
    sendCredentials(credentials: { username?: string; password?: string; target?: string }): void;
    /** Presses and releases a key (or only one of the two, with `down`). `code` is the name of the physical key. */
    sendKey(keysym: number, code: string | null, down?: boolean): void;
    sendCtrlAltDel(): void;
    focus(options?: FocusOptions): void;
    blur(): void;
    /** Makes text the remote desktop's clipboard. */
    clipboardPasteFrom(text: string): void;
    getImageData(): ImageData;
    toDataURL(type?: string, encoderOptions?: number): string;

    // What the app reaches into, because nothing public offers it (checked against 1.7.0 by the tests).
    _decoders: Record<number, unknown>;
    _fbWidth: number;
    _fbHeight: number;
    static messages: { clientEncodings(sock: unknown, encodings: number[]): void };
  }
}
