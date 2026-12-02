import { Activity, useEffect, useState } from "react";
import { useLocation } from "react-router-dom";
import { CmsScreen } from "@/screens/CmsScreen";

/**
 * CMS 页常驻容器：和 HomeStack/SubscribeStack 同样的 keep-alive 模式。
 *
 * 切到直播/订阅页时只隐藏（Activity mode=hidden），保留分区选择、列表、
 * 滚动位置和站点配置草稿；回到 /cms 时无需重新拉取。
 */
export function CmsStack() {
  const { pathname } = useLocation();
  const active = pathname.startsWith("/cms");
  const [visited, setVisited] = useState(active);

  useEffect(() => {
    if (active) setVisited(true);
  }, [active]);

  return (
    <Activity mode={active ? "visible" : "hidden"}>
      {(visited || active) ? <CmsScreen /> : null}
    </Activity>
  );
}
