import axios from "axios";

export const baseURL = "/api";

export const apiClient = axios.create({
  baseURL,
  timeout: 30_000,
  withCredentials: true,
});
