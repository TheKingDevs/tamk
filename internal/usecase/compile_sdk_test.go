package usecase

import "testing"

func TestCompileSDKOrdering(t *testing.T) {
	if !(compileSDK{Major: 37, Minor: 1}).after(compileSDK{Major: 37}) {
		t.Error("37.1 must be after 37.0")
	}
	if (compileSDK{Major: 37}).after(compileSDK{Major: 37, Minor: 1}) {
		t.Error("37.0 must not be after 37.1")
	}
	if got := maxCompileSDK(compileSDK{Major: 36}, compileSDK{Major: 37, Minor: 1}); got != (compileSDK{Major: 37, Minor: 1}) {
		t.Errorf("maxCompileSDK = %s, want 37.1", got)
	}
	if got := (compileSDK{Major: 37, Minor: 1}).String(); got != "37.1" {
		t.Errorf("String = %q, want 37.1", got)
	}
	if got := (compileSDK{Major: 36}).String(); got != "36" {
		t.Errorf("String = %q, want 36", got)
	}
}

func TestParseAARMetadataMinor(t *testing.T) {
	got := parseAARMetadataMinCompileSDK("aarFormatVersion=1.0\nminCompileSdk=37\nminCompileMinorSdk=1\nminSdk=24\n")
	if got != (compileSDK{Major: 37, Minor: 1}) {
		t.Errorf("parse = %s, want 37.1", got)
	}
	got = parseAARMetadataMinCompileSDK("minCompileSdk=35\n")
	if got != (compileSDK{Major: 35}) {
		t.Errorf("parse without minor = %s, want 35", got)
	}
}

const sdkIndexFixture = `<?xml version="1.0" encoding="UTF-8"?>
<sdk-repository>
  <remotePackage path="platforms;android-37.2-beta1">
    <channelRef ref="channel-0"/>
    <archives><archive><complete><size>1</size><checksum type="sha1">aaaa</checksum><url>platform-37.2-beta1_r01.zip</url></complete></archive></archives>
  </remotePackage>
  <remotePackage path="platforms;android-37.1">
    <channelRef ref="channel-3"/>
    <archives><archive><complete><size>2</size><checksum type="sha1">bbbb</checksum><url>platform-37.1-canary.zip</url></complete></archive></archives>
  </remotePackage>
  <remotePackage path="platforms;android-37.1">
    <channelRef ref="channel-0"/>
    <archives><archive><complete><size>67500655</size><checksum type="sha1">62AEBA1EC09C2B1FDF888E79549DAF678FA0D75F</checksum><url>platform-37.1_r01.zip</url></complete></archive></archives>
  </remotePackage>
  <remotePackage path="platforms;android-37.0">
    <channelRef ref="channel-0"/>
    <archives><archive><complete><size>3</size><checksum type="sha1">cccc</checksum><url>platform-37.0_r02.zip</url></complete></archive></archives>
  </remotePackage>
</sdk-repository>`

func TestParsePlatformIndex(t *testing.T) {
	archive, err := parsePlatformIndex([]byte(sdkIndexFixture), compileSDK{Major: 37, Minor: 1})
	if err != nil {
		t.Fatal(err)
	}
	if archive.ZipName != "platform-37.1_r01.zip" {
		t.Errorf("ZipName = %q, want the stable 37.1 archive from the index", archive.ZipName)
	}
	if archive.SHA1 != "62aeba1ec09c2b1fdf888e79549daf678fa0d75f" || archive.Size != 67500655 {
		t.Errorf("archive = %+v, want index checksum/size", archive)
	}
	if _, err := parsePlatformIndex([]byte(sdkIndexFixture), compileSDK{Major: 38, Minor: 1}); err == nil {
		t.Error("missing platform resolved without error")
	}
}
