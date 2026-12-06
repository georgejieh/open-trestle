import { Route, Routes, createHashRouter } from "react-router";

export const router = createHashRouter([{ path: "/settings", element: <Settings /> }]);

export function AppRoutes(): JSX.Element {
  return (
    <Routes>
      <Route path="/" element={<Home />} />
    </Routes>
  );
}
