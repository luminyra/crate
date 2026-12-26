import { Unserved, useHost } from "@luminyra/console/embed";

import { AddAppButton } from "@/components/add-app-button";

// NotServed is what a page shows when the app picked in a unified console is
// none of crate's, which who may change settings can change on the spot.
export function NotServed() {
  const app = useHost()?.app;
  return (
    <>
      <Unserved />
      <div className="mt-5 flex justify-center">
        <AddAppButton appId={app} primary />
      </div>
    </>
  );
}
