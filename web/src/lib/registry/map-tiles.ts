import type { TileLayerOptions } from 'leaflet';

// OSM requires its canonical host, visible attribution and a browser Referer.
// Share this configuration between Timeline previews and record details.
export const mapTileUrl = 'https://tile.openstreetmap.org/{z}/{x}/{y}.png';
export const mapTileOptions: TileLayerOptions = {
	maxZoom: 18,
	referrerPolicy: 'origin',
	attribution: '© <a href="https://www.openstreetmap.org/copyright" target="_blank" rel="noopener">OpenStreetMap</a> contributors'
};
