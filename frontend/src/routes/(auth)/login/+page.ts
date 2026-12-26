import type { PageLoad } from './$types';

export const load: PageLoad = ({ url, data }) => {
    return {
        ...data,
        redirectTo: url.searchParams.get('redirectTo') || undefined
    };
};
