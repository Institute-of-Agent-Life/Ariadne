ObjC.import("Foundation");
ObjC.import("AppKit");
ObjC.import("Quartz");

// Prints the text layer of every page and writes one picture of each.
function run([input, output]) {
	const doc = $.PDFDocument.alloc.initWithURL($.NSURL.fileURLWithPath(input));
	if (doc.isNil() || doc.isLocked) throw new Error("unreadable");
	const pages = [];
	for (let i = 0; i < doc.pageCount; i++) {
		const page = doc.pageAtIndex(i);
		const { width, height } = page.boundsForBox(1).size;
		const scale = 1600 / Math.max(width, height, 1);
		const size = [width, height].map((x) => Math.round(x * scale));
		if (page.rotation % 180 !== 0) size.reverse();
		const image = page.thumbnailOfSizeForBox($.NSMakeSize(...size), 1);
		const bits = $.NSBitmapImageRep.imageRepWithData(image.TIFFRepresentation);
		const png = bits.representationUsingTypeProperties(4, $.NSDictionary.dictionary);
		if (!png.writeToFileAtomically(`${output}/p${i + 1}.png`, false)) throw new Error("picture");
		pages.push(ObjC.unwrap(page.string) || "");
	}
	const v = $.NSProcessInfo.processInfo.operatingSystemVersion;
	return JSON.stringify({ os: [v.majorVersion, v.minorVersion, v.patchVersion].join("."), pages });
}
