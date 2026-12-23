ObjC.import("Foundation");
ObjC.import("AppKit");
ObjC.import("Quartz");

// Prints how many pages there are, and then the text layer and a picture of
// each, one JSON value a line. The caller reads along and may stop at any page.
function run([input]) {
	const out = $.NSFileHandle.fileHandleWithStandardOutput;
	const say = (x) => out.writeData($(JSON.stringify(x) + "\n").dataUsingEncoding($.NSUTF8StringEncoding));
	const doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(input));
	if (doc.isNil() || doc.isLocked) throw new Error("unreadable");
	const v = $.NSProcessInfo.processInfo.operatingSystemVersion;
	say({ os: [v.majorVersion, v.minorVersion, v.patchVersion].join("."), pages: Number(doc.pageCount) });
	for (let i = 0; i < doc.pageCount; i++) {
		const page = doc.pageAtIndex(i);
		const { width, height } = page.boundsForBox(1).size;
		const scale = 1600 / Math.max(width, height, 1);
		const size = [width, height].map((x) => Math.round(x * scale));
		if (page.rotation % 180 !== 0) size.reverse();
		const image = page.thumbnailOfSizeForBox($.NSMakeSize(...size), 1);
		const bits = $.NSBitmapImageRep.imageRepWithData(image.TIFFRepresentation);
		const png = bits.representationUsingTypeProperties(4, $.NSDictionary.dictionary);
		say({ text: ObjC.unwrap(page.string) || "", image: ObjC.unwrap(png.base64EncodedStringWithOptions(0)) });
	}
}
