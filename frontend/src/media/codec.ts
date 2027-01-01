export type VideoCodec = 'h264' | 'vp8' | 'vp9';

/** VP9 profile 0, 8-bit 4:2:0 matches the FrameBus software encoder. */
export function webCodec(codec: VideoCodec) {
  return codec === 'vp8' ? 'vp8' : codec === 'vp9' ? 'vp09.00.31.08' : undefined;
}

export function receiverCodecs(codec: VideoCodec, available: RTCRtpCodec[]) {
  return available.filter(c => {
    if (c.mimeType.toLowerCase() !== `video/${codec}`) return false;
    const fmtp = c.sdpFmtpLine || '';
    if (codec === 'h264') return /(?:^|;)\s*packetization-mode=1(?:;|$)/.test(fmtp);
    if (codec === 'vp9') return !/(?:^|;)\s*profile-id=(?!0(?:;|$))/.test(fmtp);
    return true;
  });
}
