declare module "xgplayer";
declare module "xgplayer-flv";
declare module "xgplayer-hls.js";

interface Window {
  DtvTV?: {
    notifyRoute?(route: string): void;
    exit?(): void;
    playVideo?(url: string, format: string, platform?: string): void;
    stopVideo?(): void;
    pauseVideo?(): void;
    resumeVideo?(): void;
    videoBackend?(): string;
  };
  DtvTVVideoListener?: (type: string) => void;
}
