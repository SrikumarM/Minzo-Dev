// SPDX-License-Identifier: Apache-2.0
//
// Not found: any path the router does not know. Props: see the route table in app.jsx.

export default function NotFound() {
  return (
    <>
      <h1>Page not found</h1>
      <div className="sheet">
        <div className="panel">
          <p>There is no page at this address. Check the link, or open the Dashboard from the navigation.</p>
        </div>
      </div>
    </>
  );
}
