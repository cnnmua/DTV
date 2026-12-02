import { Navigate, Route, Routes } from "react-router-dom";
import { AppShell } from "@/components/shell/AppShell";
import { NotFoundPage } from "@/screens/NotFoundPage";

/**
 * 路由表。
 *
 * 旧项目是 Next.js App Router 的 6 个 app/{平台}/page.tsx，URL 带尾斜杠
 *（trailingSlash: true），且 `usePathname()` 的比较在 4 个组件里各自硬编码。
 * 这里集中一张表；URL 形状保持一致（含 /player?platform=&roomId=），
 * 以便沿用旧的深链接习惯。
 *
 * `/custom` 是旧版"自定义分区"的地址，现在改叫订阅分区（`/subscribe`），
 * 保留一条重定向，旧的书签/深链接不会 404。
 */
export const ROUTES = {
  home: "/",
  cms: "/cms",
  huya: "/huya",
  douyin: "/douyin",
  bilibili: "/bilibili",
  subscribe: "/subscribe",
  custom: "/custom",
  player: "/player",
} as const;

/** 首页 / 播放页都由 AppShell 里的常驻容器渲染，路由只需要占位。 */
function PlaceholderRoute() {
  return null;
}

export function AppRoutes() {
  return (
    <Routes>
      <Route element={<AppShell />}>
        <Route path="/" element={<PlaceholderRoute />} />
        <Route path="/cms" element={<PlaceholderRoute />} />
        <Route path="/huya" element={<PlaceholderRoute />} />
        <Route path="/douyin" element={<PlaceholderRoute />} />
        <Route path="/bilibili" element={<PlaceholderRoute />} />
        <Route path="/subscribe" element={<PlaceholderRoute />} />
        <Route path="/custom" element={<Navigate to="/subscribe" replace />} />
        <Route path="/player" element={<PlaceholderRoute />} />
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}
