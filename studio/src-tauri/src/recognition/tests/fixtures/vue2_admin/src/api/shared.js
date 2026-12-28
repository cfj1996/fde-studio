import axios from 'axios';

export function getStoreOptions() {
  return axios.get('/admin/common/stores');
}
