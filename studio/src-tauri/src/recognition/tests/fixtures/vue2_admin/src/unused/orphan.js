import axios from 'axios';

export function orphanCall() {
  return axios.post('/admin/orphan/cleanup');
}
