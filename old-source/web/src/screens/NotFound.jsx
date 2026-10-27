// SPDX-License-Identifier: Apache-2.0
//
// Not found: any path the router does not know. Props: see the route table in app.jsx.
import { Empty } from '../ui/Empty.jsx';
import { PageHeader } from '../ui/PageHeader.jsx';

export default function NotFound() {
  return (
    <>
      <PageHeader title="Page not found" />
      <Empty>There is no page at this address. Check the link, or open the Dashboard from the sidebar.</Empty>
    </>
  );
}
