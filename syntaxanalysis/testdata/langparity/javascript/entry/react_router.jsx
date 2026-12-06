import { Route, Routes, createBrowserRouter } from "react-router-dom";

export const router = createBrowserRouter([
  { path: "/", element: <Home /> },
  { path: `/users/${section}`, element: <Users /> },
]);

export function App() {
  return (
    <Routes>
      <Route path="/about" element={<About />} />
      <Route path={"/contact"}>
        <Route path={detailPath} element={<Detail />} />
      </Route>
    </Routes>
  );
}
