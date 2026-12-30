import { CrateClient, type HttpOptions } from '@luminyra/crate'

declare const options: HttpOptions
new CrateClient(options).getPartAddresses({ key: 'app/file', numbers: [1] })
// @ts-expect-error A path variable must be present.
new CrateClient(options).deleteFile({})

import { uploadResumable, type UploadTransfer, type UploadCheckpoint } from '@luminyra/crate'
declare const transfer: UploadTransfer
declare const checkpoint: UploadCheckpoint
uploadResumable(new CrateClient(options), transfer, new Blob(), { purpose: 'doc', checkpoint })
