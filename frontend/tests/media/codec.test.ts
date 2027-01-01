import { expect, it } from 'vitest';
import { receiverCodecs, webCodec } from '../../src/media/codec';

const available = [
  { mimeType: 'video/H264', sdpFmtpLine: 'packetization-mode=1;profile-level-id=42e01f' },
  { mimeType: 'video/H264', sdpFmtpLine: 'packetization-mode=0' },
  { mimeType: 'video/VP8' },
  { mimeType: 'video/VP9' },
  { mimeType: 'video/VP9', sdpFmtpLine: 'profile-id=0' },
  { mimeType: 'video/VP9', sdpFmtpLine: 'profile-id=2' },
] as RTCRtpCodec[];

it('selects the exact negotiated video format and rejects VP9 profile 2', () => {
  expect(receiverCodecs('h264', available)).toEqual([available[0]]);
  expect(receiverCodecs('vp8', available)).toEqual([available[2]]);
  expect(receiverCodecs('vp9', available)).toEqual([available[3], available[4]]);
  expect(webCodec('vp8')).toBe('vp8');
  expect(webCodec('vp9')).toBe('vp09.00.31.08');
});
